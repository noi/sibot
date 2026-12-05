#!/usr/bin/env bash
# Runs tofu in deploy/ for make tofu-init, tofu-plan and tofu-apply, the way
# setup.sh and deploy.sh do: billed to the sibot project and, before a plan
# or an apply, with deploy/image.auto.tfvars matching the image the services
# run, per the state.
set -euo pipefail

cd "$(dirname "$0")/.."
prog=tofu
# shellcheck source=deploy/lib.sh
. deploy/lib.sh

case ${1:-} in
plan | apply)
	[ -d deploy/.terraform ] || die "OpenTofu isn't initialized in deploy/; run make setup (or make tofu-init)"
	sync_image
	;;
esac
tf "$@"
