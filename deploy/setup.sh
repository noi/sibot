#!/usr/bin/env bash
# make setup: builds sibot's base on Google Cloud (project, billing, state
# bucket, the OpenTofu base without the services, the master key) and its
# Anthropic workload identity federation, asking for what it needs. Run it
# again to resume after a failure: it skips what is done, and keeps its
# answers in deploy/setup.env (not committed). make deploy then creates the
# services. See "Deploying to Google Cloud" in README.md.
set -euo pipefail

cd "$(dirname "$0")/.."
prog=setup
# shellcheck source=deploy/lib.sh
. deploy/lib.sh

ANT=${ANT:-ant}
# deploy/tool runs it too.
export ANT
# The ant profile setup signs in to Anthropic with, kept apart from the
# default one.
ant_profile=sibot-setup

state=deploy/setup.env
if [ -f "$state" ]; then
	# shellcheck source=/dev/null
	. "$state"
fi

# save KEY VALUE records an answer in setup.env and sets it here.
save() {
	case $2 in *"'"* | *"
"*) die "can't record $1=$2" ;; esac
	printf -v "$1" '%s' "$2"
	{
		if [ -f "$state" ]; then
			grep -v "^$1=" "$state" || true
		else
			echo "# make setup's answers and what it made; read again by every run. Not committed."
		fi
		printf "%s='%s'\n" "$1" "$2"
	} > "$state.new"
	mv "$state.new" "$state"
}

forget() {
	[ -f "$state" ] || return 0
	{ grep -v "^$1=" "$state" || true; } > "$state.new"
	mv "$state.new" "$state"
	unset "$1"
}

step "Tools"
missing=
need() {
	command -v "$1" > /dev/null 2>&1 && return
	say "missing: $1; $2"
	missing=1
}
need gcloud "install the Google Cloud CLI: https://cloud.google.com/sdk/docs/install (or brew install --cask gcloud-cli)"
need "$TOFU" "install OpenTofu: https://opentofu.org/docs/intro/install/ (or brew install opentofu)"
need "$ANT" "install Anthropic's CLI: brew install anthropics/tap/ant (or go install github.com/anthropics/anthropic-cli/v2/cmd/ant@latest)"
need "$GO" "install Go: https://go.dev/dl/ (or brew install go)"
[ -z "$missing" ] || die "install what is missing, then run make setup again"

account=$(gcloud auth list --filter=status:ACTIVE --format='value(account)' 2> /dev/null | head -n 1 || true)
if [ -z "$account" ]; then
	say "gcloud isn't signed in."
	confirm "Run gcloud auth login now?" || die "sign in with gcloud auth login, then run make setup again"
	gcloud auth login
	account=$(gcloud auth list --filter=status:ACTIVE --format='value(account)' | head -n 1)
	[ -n "$account" ] || die "gcloud still has no active account"
fi
say "gcloud account: $account"
case $account in
*.gserviceaccount.com) member="serviceAccount:$account" ;;
*) member="user:$account" ;;
esac
if ! gcloud auth application-default print-access-token > /dev/null 2>&1; then
	say "OpenTofu signs in with Application Default Credentials, which aren't set up."
	confirm "Run gcloud auth application-default login now?" ||
		die "run gcloud auth application-default login, then make setup again"
	gcloud auth application-default login
fi

step "Project"
if [ -z "${PROJECT:-}" ]; then
	if confirm "Create a new Google Cloud project for sibot? (n: use one you have)"; then
		say "Project IDs are 6 to 30 lowercase letters, digits and hyphens, starting with a letter, and unique across Google Cloud."
		ask id "New project ID"
		echo "$id" | grep -Eq '^[a-z][a-z0-9-]{4,28}[a-z0-9]$' || die "$id isn't a valid project ID"
		save PROJECT_CREATED 1
	else
		gcloud projects list --format='table(projectId,name)' >&2 || true
		ask id "Project ID"
		gcloud projects describe "$id" > /dev/null || die "can't open the project $id"
		save PROJECT_CREATED 0
	fi
	save PROJECT "$id"
fi
if ! gcloud projects describe "$PROJECT" > /dev/null 2>&1; then
	[ "${PROJECT_CREATED:-0}" = 1 ] ||
		die "can't open the project $PROJECT; check the gcloud account, or remove PROJECT from $state to pick another"
	if ! gcloud projects create "$PROJECT" --name sibot; then
		id=$PROJECT
		forget PROJECT
		die "couldn't create $id; run make setup again to pick another ID"
	fi
fi
parent=$(gcloud projects describe "$PROJECT" --format='value(parent.type)')
say "project: $PROJECT${parent:+ (in a $parent)}"

step "Billing"
while [ "$(gcloud billing projects describe "$PROJECT" --format='value(billingEnabled)')" != True ]; do
	accounts=$(gcloud billing accounts list --filter=open=true --format='value(name.basename(),displayName)')
	if [ -z "$accounts" ]; then
		say "You have no open billing account. Create one in the console:"
		open_url "https://console.cloud.google.com/billing/manage"
		pause "Press Enter once it is open."
		continue
	fi
	say "Open billing accounts:"
	printf '%s\n' "$accounts" | awk -F '\t' '{ printf "  %d) %s  %s\n", NR, $1, $2 }' >&2
	ask choice "Link which one to $PROJECT (number)" 1
	billing=$(printf '%s\n' "$accounts" | awk -F '\t' -v n="$choice" 'NR == n { print $1 }')
	[ -n "$billing" ] || {
		say "no billing account $choice"
		continue
	}
	gcloud billing projects link "$PROJECT" --billing-account "$billing" > /dev/null
done
say "billing: enabled"

step "Region"
if [ -z "${REGION:-}" ]; then
	say "The region holds the services, the images and the Firestore database."
	say "Firestore's location can never be changed afterwards."
	ask region "Region" asia-northeast1
	save REGION "$region"
fi
say "region: $REGION"

step "OpenTofu state bucket"
# What the state bucket and OpenTofu's first plan need before OpenTofu
# enables the rest.
gcloud services enable cloudresourcemanager.googleapis.com serviceusage.googleapis.com storage.googleapis.com \
	--project "$PROJECT"
[ -n "${STATE_BUCKET:-}" ] || save STATE_BUCKET "$PROJECT-tofu-state"
if ! gcloud storage buckets describe "gs://$STATE_BUCKET" --project "$PROJECT" > /dev/null 2>&1; then
	gcloud storage buckets create "gs://$STATE_BUCKET" --project "$PROJECT" --location "$REGION" \
		--uniform-bucket-level-access --public-access-prevention
fi
# Versioned, so a bad state write can be undone.
if [ "$(gcloud storage buckets describe "gs://$STATE_BUCKET" --project "$PROJECT" --format='value(versioning_enabled)')" != True ]; then
	gcloud storage buckets update "gs://$STATE_BUCKET" --project "$PROJECT" --versioning
fi
say "state bucket: gs://$STATE_BUCKET"

step "OpenTofu settings"
tfvars=deploy/terraform.tfvars
if [ ! -f "$tfvars" ]; then
	cat > "$tfvars" << EOF
# Written by make setup, which doesn't write it again; edit it freely.
project_id    = "$PROJECT"
region        = "$REGION"
admin_members = ["$member"]
deployers     = ["$member"]
state_bucket  = "$STATE_BUCKET"
EOF
	say "wrote $tfvars"
fi
grep -Eq "^project_id *= *\"$PROJECT\"" "$tfvars" ||
	die "$tfvars is for another project; move it away and run make setup again"
grep -Eq '^state_bucket *=' "$tfvars" || printf 'state_bucket  = "%s"\n' "$STATE_BUCKET" >> "$tfvars"
printf 'bucket = "%s"\n' "$STATE_BUCKET" > deploy/backend.hcl
tf init -input=false -backend-config=backend.hcl > "$tmp/init.log" 2>&1 || {
	cat "$tmp/init.log" >&2
	die "tofu init failed"
}
sync_image

step "Base infrastructure (OpenTofu)"
say "Everything but the two services, which make deploy creates. Check the plan and answer yes."
tf apply || die "the apply didn't finish; run make setup again to resume"

step "Master key"
versions=$(gcloud secrets versions list sibot-master-key --project "$PROJECT" --format='value(name,state)')
enabled=$(printf '%s\n' "$versions" | awk 'toupper($2) == "ENABLED"')
if [ -n "$enabled" ]; then
	say "sibot-master-key has a value"
elif [ -n "$versions" ]; then
	die "sibot-master-key has versions but none is enabled; enable the right one (gcloud secrets versions enable). A new key couldn't open what the old one sealed."
else
	# Straight from keygen to Secret Manager; no copy anywhere else.
	key=$("$GO" run ./cmd/sibot keygen) || die "keygen failed"
	printf '%s\n' "$key" | gcloud secrets versions add sibot-master-key --data-file=- --project "$PROJECT" > /dev/null
	unset key
	say "sibot-master-key: added a new key"
fi

step "Anthropic workload identity federation"
# anthropic_login makes sure the ant profile has an org:admin token. It
# returns 1 when the account can't use the Admin API (an individual Console
# account, or no admin role), which signing in again won't change.
anthropic_login() {
	local rc
	while :; do
		tool anthropic org -profile "$ant_profile" > /dev/null && return 0
		rc=$?
		[ "$rc" != 4 ] || return 1
		[ "$rc" = 3 ] || die "couldn't reach Anthropic's Admin API"
		say "Sign in to Anthropic as an organization admin (an Admin API key won't do):"
		say "  $ANT auth login --profile $ant_profile --scope org:admin"
		confirm "Run it now?" || die "sign in as above, then run make setup again"
		env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN "$ANT" auth login --profile "$ant_profile" --scope org:admin || true
		say "(ant may now use $ant_profile by default; switch back with: $ANT profile activate <profile>)"
	done
}

# anthropic_api makes the issuer, service account and rules through the
# Admin API.
anthropic_api() {
	local workspaces choice ws outputs result key value
	if [ -z "${ANTHROPIC_WORKSPACE_ID:-}" ]; then
		workspaces=$(tool anthropic workspaces -profile "$ant_profile") || die "couldn't list the workspaces"
		say "The workspace the bots' agents, sessions and memory live in:"
		printf '%s\n' "$workspaces" | awk '{ id = $1; $1 = ""; printf "  %d) %s %s\n", NR, id, $0 }' >&2
		ask choice "Workspace (number, or an ID)"
		case $choice in
		wrkspc_*) ws=$choice ;;
		*) ws=$(printf '%s\n' "$workspaces" | awk -v n="$choice" 'NR == n { print $1 }') ;;
		esac
		[ -n "$ws" ] || die "no workspace $choice"
		save ANTHROPIC_WORKSPACE_ID "$ws"
	fi
	outputs=$(tf output -json) || die "tofu output failed"
	result=$(printf '%s' "$outputs" | tool anthropic wif -profile "$ant_profile" -project "$PROJECT" \
		-workspace "$ANTHROPIC_WORKSPACE_ID" ${ANTHROPIC_SERVICE_ACCOUNT_ID:+-service-account "$ANTHROPIC_SERVICE_ACCOUNT_ID"}) ||
		die "setting up federation failed; run make setup again to resume"
	while IFS='=' read -r key value; do
		case $key in
		ANTHROPIC_ORGANIZATION_ID | ANTHROPIC_SERVICE_ACCOUNT_ID | ANTHROPIC_BOT_RULE_ID | ANTHROPIC_ADMIN_RULE_ID) save "$key" "$value" ;;
		*) die "unexpected line from deploy/tool: $key" ;;
		esac
	done << EOF
$result
EOF
}

# anthropic_console is for sign-ins the Admin API won't serve: it prints
# what the Claude Console's rules need and asks for their IDs.
anthropic_console() {
	local outputs subjects svc sub email id
	outputs=$(tf output -json) || die "tofu output failed"
	subjects=$(printf '%s' "$outputs" | tool subjects) || die "couldn't read the services' service accounts"
	say "Anthropic's Admin API isn't open to this sign-in. An individual Console account must set up an"
	say "organization first (https://platform.claude.com/settings/organization), and only admins may use it."
	say "Either do that and run make setup again, which then makes everything through the API,"
	say "or make the rules in the Claude Console now."
	confirm "Make them in the Console now?" ||
		die "set up the organization (or sign in as an admin), then run make setup again"
	say ""
	say "In the Claude Console's Workload identity page (Connect workload makes the first issuer, service account"
	say "and rule together):"
	say "  - Issuer: https://accounts.google.com, keys by discovery (reuse it if it is there)."
	say "  - One Anthropic service account for both rules (sibot-$PROJECT, say), in the bots' workspace."
	say "  - Two federation rules, both: audience https://api.anthropic.com; target that service account;"
	say "    the bots' workspace; scope workspace:developer. Match the claims sub and email, both, exactly"
	say "    (never a subject prefix). Copy the values below rather than typing them: a rule that is one"
	say "    character off fails only when the service first calls Claude."
	while read -r svc sub email; do
		say ""
		say "      Rule sibot-$PROJECT-$svc"
		say "        sub:   $sub"
		say "        email: $email"
	done << EOF
$subjects
EOF
	say ""
	say "  If a service later fails with \"oauth token request failed (status 401)\", the Console's"
	say "  authentication history says which rule check failed:"
	say "    https://platform.claude.com/keys/workload-identity?tab=history"
	open_url "https://platform.claude.com/keys/workload-identity"
	pause "Press Enter once both rules exist."
	for svc in bot admin; do
		while :; do
			ask id "Rule ID of sibot-$PROJECT-$svc (fdrl_...)"
			case $id in fdrl_*) break ;; esac
			say "a rule ID starts with fdrl_"
		done
		if [ "$svc" = bot ]; then save ANTHROPIC_BOT_RULE_ID "$id"; else save ANTHROPIC_ADMIN_RULE_ID "$id"; fi
	done
	say "The organization ID is on https://platform.claude.com/settings/organization."
	while :; do
		ask id "Organization ID"
		printf '%s\n' "$id" | grep -Eq '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' && break
		say "an organization ID looks like 00000000-0000-0000-0000-000000000000"
	done
	save ANTHROPIC_ORGANIZATION_ID "$id"
}

if [ -n "${ANTHROPIC_BOT_RULE_ID:-}" ] && [ -n "${ANTHROPIC_ADMIN_RULE_ID:-}" ] && [ -n "${ANTHROPIC_ORGANIZATION_ID:-}" ]; then
	say "federation rules: $ANTHROPIC_BOT_RULE_ID (bot), $ANTHROPIC_ADMIN_RULE_ID (admin)"
elif anthropic_login; then
	anthropic_api
else
	anthropic_console
fi
cat > deploy/anthropic.auto.tfvars << EOF
# Written by make setup: each service's Anthropic federation rule. Not committed.
anthropic = {
  bot_rule_id     = "$ANTHROPIC_BOT_RULE_ID"
  admin_rule_id   = "$ANTHROPIC_ADMIN_RULE_ID"
  organization_id = "$ANTHROPIC_ORGANIZATION_ID"
}
EOF
# Changes nothing until make deploy has made the services.
tf apply || die "the apply didn't finish; run make setup again to resume"

step "Sign-in to the admin UI (IAP OAuth)"
# iap_client_set: whether IAP has a custom OAuth client for the project.
iap_client_set() {
	local id
	for level in project iap_web; do
		if [ "$level" = project ]; then
			id=$(gcloud iap settings get --project "$PROJECT" --format='value(accessSettings.oauthSettings.clientId)' 2> /dev/null || true)
		else
			id=$(gcloud iap settings get --project "$PROJECT" --resource-type=iap_web --format='value(accessSettings.oauthSettings.clientId)' 2> /dev/null || true)
		fi
		[ -z "$id" ] || return 0
	done
	return 1
}
# iap_own_client sets IAP's OAuth client to one made by hand. The secret
# goes to IAP through a file only this user can read, removed right after.
iap_own_client() {
	say "3. Clients: Create client; Application type: Web application; Name: sibot IAP; Create."
	say "   Copy the client ID and the secret from the dialog that follows (the secret may not be shown again)."
	open_url "https://console.cloud.google.com/auth/clients?project=$PROJECT"
	ask client_id "Client ID"
	[ -n "$client_id" ] || die "no client ID"
	say ""
	say "4. Open that client, add this Authorized redirect URI, and Save:"
	say "   https://iap.googleapis.com/v1/oauth/clientIds/$client_id:handleRedirect"
	pause
	printf 'Client secret (not shown): ' >&2
	IFS= read -rs client_secret || die "no answer (end of input)"
	echo >&2
	(
		umask 077
		printf 'accessSettings:\n  oauthSettings:\n    clientId: %s\n    clientSecret: %s\n' "$client_id" "$client_secret" > "$tmp/iap.yaml"
	)
	unset client_secret
	gcloud iap settings set "$tmp/iap.yaml" --project "$PROJECT" > /dev/null || {
		rm -f "$tmp/iap.yaml"
		die "gcloud iap settings set failed"
	}
	rm -f "$tmp/iap.yaml"
}
if [ "$parent" = organization ] || [ "$parent" = folder ]; then
	say "The project is in an organization: IAP signs its users in with Google's own OAuth client. Nothing to do."
elif iap_client_set; then
	say "IAP has an OAuth client for the project"
else
	say "In a project outside an organization, IAP needs an OAuth client of the project's own,"
	say "which Google lets you make only in the console. Three pages, then setup hands the client to IAP:"
	say ""
	say "1. Branding: Get started; App name: sibot; User support email: yours; Next;"
	say "   Audience: External; Next; Contact information: yours; Next; agree; Create."
	open_url "https://console.cloud.google.com/auth/branding?project=$PROJECT"
	pause
	say ""
	say "2. Audience: under Test users, Add users: $account (and every other admin_members user)."
	say "   While the app is in testing, only test users can sign in."
	open_url "https://console.cloud.google.com/auth/audience?project=$PROJECT"
	pause
	say ""
	say ""
	# The IAP page has no project settings to auto-generate a client in
	# while there is no application, so the client is made by hand and set
	# on the project, where sibot-admin picks it up once make deploy makes it.
	iap_own_client
	while ! iap_client_set; do
		say "IAP's project settings show no OAuth client yet."
		say "  r) check again   m) give IAP a client again   s) skip for now"
		ask choice "Choice" r
		case $choice in
		m) iap_own_client ;;
		s)
			say "Skipped: the admin UI won't let anyone in until this is done; run make setup again."
			break
			;;
		esac
	done
fi

step "Deploy settings"
tf output -raw deploy_env > deploy/deploy.env.new && mv deploy/deploy.env.new deploy/deploy.env
say "wrote deploy/deploy.env"

say ""
if [ -n "$(tf_output admin_url)" ]; then
	say "The base is up to date. make deploy ships the checked-out commit."
else
	say "The base is ready. Next: make deploy, which builds sibot and creates both services."
fi
