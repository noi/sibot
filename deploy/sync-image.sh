#!/usr/bin/env bash
# Makes deploy/image.auto.tfvars match the image the services run, per the
# state, before make tofu-plan or make tofu-apply.
set -euo pipefail

cd "$(dirname "$0")/.."
prog=sync-image
# shellcheck source=deploy/lib.sh
. deploy/lib.sh

[ -d deploy/.terraform ] || die "OpenTofu isn't initialized in deploy/; run make setup (or make tofu-init)"
sync_image
