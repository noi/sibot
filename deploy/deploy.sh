#!/usr/bin/env bash
# Builds the image of HEAD with Cloud Build and deploys sibot-bot, then
# sibot-admin. Run through make deploy; see "Deploying to Google Cloud" in
# README.md.
set -euo pipefail

cd "$(dirname "$0")/.."

die() {
	echo "deploy: $*" >&2
	exit 1
}

command -v gcloud > /dev/null || die "gcloud is not installed"
account=$(gcloud auth list --filter=status:ACTIVE --format='value(account)' 2> /dev/null || true)
[ -n "$account" ] || die "gcloud has no active account; run: gcloud auth login"

env_file=deploy/deploy.env
[ -f "$env_file" ] || die "$env_file is missing; make it with: (cd deploy && tofu output -raw deploy_env > deploy.env)"
# shellcheck source=/dev/null
. "$env_file"
missing=()
for v in PROJECT REGION IMAGE_REPOSITORY BUILD_SERVICE_ACCOUNT SOURCE_BUCKET; do
	[ -n "${!v:-}" ] || missing+=("$v")
done
[ "${#missing[@]}" -eq 0 ] || die "$env_file doesn't set ${missing[*]}"

# Untracked files would be uploaded too, and wouldn't match the commit.
[ -z "$(git status --porcelain)" ] || die "the working tree isn't clean; commit or remove the changes first"

git fetch --quiet origin main
sha=$(git rev-parse HEAD)
main=$(git rev-parse origin/main)
if [ "$sha" != "$main" ]; then
	[ "${ALLOW_UNPUSHED:-}" = 1 ] ||
		die "HEAD ($sha) isn't origin/main ($main), so CI hasn't tested it; check out main, or set ALLOW_UNPUSHED=1"
	echo "deploy: warning: deploying $sha, which isn't origin/main and may not have passed CI" >&2
fi

image="$IMAGE_REPOSITORY/sibot:$sha"
echo "deploy: building $image as $account"
gcloud builds submit . \
	--project "$PROJECT" \
	--region "$REGION" \
	--config deploy/cloudbuild.yaml \
	--substitutions "_IMAGE=$image,_REVISION=$sha" \
	--service-account "projects/$PROJECT/serviceAccounts/$BUILD_SERVICE_ACCOUNT" \
	--gcs-source-staging-dir "gs://$SOURCE_BUCKET/source"

# The bot service first: the admin UI may rely on what the new bots
# understand. Each keeps its own settings, which OpenTofu manages. After a
# rollback, traffic stays pinned to a revision until it is sent back to the
# latest one.
for service in sibot-bot sibot-admin; do
	gcloud run deploy "$service" --image "$image" --region "$REGION" --project "$PROJECT" --quiet
	gcloud run services update-traffic "$service" --to-latest --region "$REGION" --project "$PROJECT" --quiet
done

for service in sibot-bot sibot-admin; do
	url=$(gcloud run services describe "$service" --region "$REGION" --project "$PROJECT" --format='value(status.url)')
	echo "$service: $url"
done
