#!/usr/bin/env bash
# make deploy: builds the image of HEAD with Cloud Build unless it exists,
# then applies the two services with it through OpenTofu, sibot-bot before
# sibot-admin (the admin service depends on the bot's URL). The first deploy
# creates them. See "Deploying to Google Cloud" in README.md.
set -euo pipefail

cd "$(dirname "$0")/.."
prog=deploy
# shellcheck source=deploy/lib.sh
. deploy/lib.sh

for c in gcloud "$TOFU" "$GO" git; do
	command -v "$c" > /dev/null || die "$c is not installed"
done
account=$(gcloud auth list --filter=status:ACTIVE --format='value(account)' 2> /dev/null || true)
[ -n "$account" ] || die "gcloud has no active account; run: gcloud auth login"

env_file=deploy/deploy.env
[ -f "$env_file" ] || die "$env_file is missing; run make setup"
# shellcheck source=/dev/null
. "$env_file"
missing=
for v in PROJECT REGION IMAGE_REPOSITORY BUILD_SERVICE_ACCOUNT SOURCE_BUCKET; do
	eval "[ -n \"\${$v:-}\" ]" || missing="$missing $v"
done
[ -z "$missing" ] || die "$env_file doesn't set$missing"
[ -d deploy/.terraform ] || die "OpenTofu isn't initialized in deploy/; run make setup (or make tofu-init)"

# Untracked files would be uploaded too, and wouldn't match the commit.
[ -z "$(git status --porcelain)" ] || die "the working tree isn't clean; commit or remove the changes first"

git fetch --quiet origin main
sha=$(git rev-parse HEAD)
main=$(git rev-parse origin/main)
if [ "$sha" != "$main" ]; then
	[ "${ALLOW_UNPUSHED:-}" = 1 ] ||
		die "HEAD ($sha) isn't origin/main ($main), so CI hasn't tested it; check out main, or set ALLOW_UNPUSHED=1"
	say "deploy: warning: deploying $sha, which isn't origin/main and may not have passed CI"
fi

image="$IMAGE_REPOSITORY/sibot:$sha"
if gcloud artifacts docker images describe "$image" --project "$PROJECT" > /dev/null 2>&1; then
	say "deploy: $image is built already"
else
	say "deploy: building $image as $account"
	gcloud builds submit . \
		--project "$PROJECT" \
		--region "$REGION" \
		--config deploy/cloudbuild.yaml \
		--substitutions "_IMAGE=$image,_REVISION=$sha" \
		--service-account "projects/$PROJECT/serviceAccounts/$BUILD_SERVICE_ACCOUNT" \
		--gcs-source-staging-dir "gs://$SOURCE_BUCKET/source"
fi

# Only the services and the IAM on them. Anything else in the plan is
# something they depend on, which make setup (or make tofu-apply) should
# have applied.
say "deploy: planning the services with the new image"
tf plan -input=false -out="$tmp/plan" -var "image=$image" \
	-target=google_cloud_run_v2_service.bot \
	-target=google_cloud_run_v2_service.admin \
	-target=google_cloud_run_v2_service_iam_member.bot_public \
	-target=google_cloud_run_v2_service_iam_member.admin_iap \
	-target=google_cloud_run_v2_service_iam_member.deployers \
	> "$tmp/plan.log" 2>&1 || {
	cat "$tmp/plan.log" >&2
	die "tofu plan failed"
}
tf show -json "$tmp/plan" > "$tmp/plan.json"
kind=$(tool plan "$tmp/plan.json" 2> "$tmp/reasons") || {
	cat "$tmp/reasons" >&2
	die "couldn't read the plan"
}

case $kind in
none)
	say "deploy: the services run $image already"
	sync_image
	;;
image | other)
	if [ "$kind" = image ]; then
		say "deploy: the plan changes only the services' image (and traffic); applying"
	else
		tf show "$tmp/plan" >&2
		say ""
		say "This deploy changes more than the services' image:"
		sed 's/^/  /' "$tmp/reasons" >&2
		confirm "Apply this plan?" n || die "nothing applied"
	fi
	status=0
	# The same image as the plan, or deploy/image.auto.tfvars (the one
	# deployed so far) would contradict it.
	tf apply -input=false -var "image=$image" "$tmp/plan" || status=$?
	# Whatever the apply got to, every later apply keeps it.
	sync_image
	[ "$status" = 0 ] || die "the apply failed; fix the cause and run make deploy again"
	;;
*)
	die "unexpected plan kind $kind"
	;;
esac

bot_url=$(tf_output bot_url)
admin_url=$(tf_output admin_url)
say ""
say "sibot-bot:   $bot_url"
say "sibot-admin: $admin_url"
say ""
say "Next: open the admin UI ($admin_url) and create a bot."
