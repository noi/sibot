#!/usr/bin/env bash
# make teardown: deletes the Google Cloud project make setup set up, after
# the project ID is typed, then the local files that name it. Anthropic's
# federation rules and service account are left, with the commands that
# archive them.
set -euo pipefail

cd "$(dirname "$0")/.."
prog=teardown
# shellcheck source=deploy/lib.sh
. deploy/lib.sh

state=deploy/setup.env
[ -f "$state" ] || die "$state is missing: there is nothing make setup set up here"
# shellcheck source=/dev/null
. "$state"
[ -n "${PROJECT:-}" ] || die "$state names no project"
local_files="deploy/setup.env deploy/terraform.tfvars deploy/anthropic.auto.tfvars deploy/image.auto.tfvars deploy/backend.hcl deploy/deploy.env deploy/.terraform"

say "This deletes the Google Cloud project $PROJECT and everything in it:"
say "  - the services sibot-bot and sibot-admin, and their images"
say "  - the Firestore database, with every bot, its Slack tokens and its threads"
say "  - the master key, and OpenTofu's state bucket gs://${STATE_BUCKET:-$PROJECT-tofu-state}"
if [ "${PROJECT_CREATED:-0}" != 1 ]; then
	say "  - and anything else in the project: make setup didn't create it"
fi
say "Google keeps a deleted project for 30 days; until then, gcloud projects undelete $PROJECT restores it."
say "Then it removes these local files: $local_files"
say "The bots' Claude agents, environments and memory stores stay in Anthropic's workspace."
say ""
ask typed "Type the project ID to delete it"
[ "$typed" = "$PROJECT" ] || die "that isn't $PROJECT; nothing deleted"

gcloud projects delete "$PROJECT" --quiet
# The list is fixed above; nothing in it has spaces.
# shellcheck disable=SC2086
rm -rf $local_files
say "deleted $PROJECT and the local files"

if [ -n "${ANTHROPIC_BOT_RULE_ID:-}${ANTHROPIC_ADMIN_RULE_ID:-}${ANTHROPIC_SERVICE_ACCOUNT_ID:-}" ]; then
	say ""
	say "Anthropic's federation rules and service account for $PROJECT are still there; archive them with:"
	for id in ${ANTHROPIC_BOT_RULE_ID:-} ${ANTHROPIC_ADMIN_RULE_ID:-}; do
		say "  ant organization:federation:rules archive --federation-rule-id $id --profile sibot-setup"
	done
	if [ -n "${ANTHROPIC_SERVICE_ACCOUNT_ID:-}" ]; then
		say "  ant organization:service-accounts archive --service-account-id $ANTHROPIC_SERVICE_ACCOUNT_ID --profile sibot-setup"
	fi
fi
