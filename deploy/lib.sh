# Shared by setup.sh, deploy.sh, teardown.sh and tofu.sh, which source
# it from the repository's root with prog set. Written for bash 3.2 (macOS).

GO=${GO:-go}
TOFU=${TOFU:-tofu}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

say() {
	printf '%s\n' "$*" >&2
}

step() {
	printf '\n== %s\n' "$*" >&2
}

die() {
	printf '%s: %s\n' "$prog" "$*" >&2
	exit 1
}

# ask VAR PROMPT [DEFAULT]: read a line into VAR.
ask() {
	local prompt=$2 answer
	[ -z "${3:-}" ] || prompt="$prompt [$3]"
	printf '%s: ' "$prompt" >&2
	IFS= read -r answer || die "no answer (end of input)"
	[ -n "$answer" ] || answer=${3:-}
	printf -v "$1" '%s' "$answer"
}

# confirm QUESTION [y|n]: the answer, with the default for an empty line.
confirm() {
	local default=${2:-y} hint='[Y/n]' answer
	[ "$default" = y ] || hint='[y/N]'
	printf '%s %s ' "$1" "$hint" >&2
	IFS= read -r answer || die "no answer (end of input)"
	case ${answer:-$default} in
	[Yy]*) return 0 ;;
	*) return 1 ;;
	esac
}

pause() {
	printf '%s ' "${1:-Press Enter when done.}" >&2
	IFS= read -r _ || die "no answer (end of input)"
}

open_url() {
	say "  $1"
	if command -v open > /dev/null 2>&1; then
		open "$1" 2> /dev/null || true
	elif command -v xdg-open > /dev/null 2>&1; then
		xdg-open "$1" > /dev/null 2>&1 || true
	fi
}

# tf runs tofu in deploy/, billing its API calls to the sibot project. With a
# user's Application Default Credentials they would otherwise go to the ADC
# file's quota project, which may be another project, or a deleted one (tofu
# init then fails with "The requested project was not found").
tf() {
	local project
	project=$(sed -n 's/^project_id *= *"\([^"]*\)".*/\1/p' deploy/terraform.tfvars 2> /dev/null | head -n 1)
	if [ -n "$project" ]; then
		GOOGLE_CLOUD_QUOTA_PROJECT=$project "$TOFU" -chdir=deploy "$@"
	else
		"$TOFU" -chdir=deploy "$@"
	fi
}

# tool runs deploy/tool, built once per run.
tool() {
	if [ ! -x "$tmp/tool" ]; then
		"$GO" build -o "$tmp/tool" ./deploy/tool || die "couldn't build deploy/tool"
	fi
	"$tmp/tool" "$@"
}

# tf_output NAME: a string output of the state, or nothing if it has none.
tf_output() {
	local outputs
	outputs=$(tf output -json) || die "tofu output failed"
	printf '%s' "$outputs" | tool output "$1"
}

# sync_image makes deploy/image.auto.tfvars name the image the services run,
# per the state, so that an apply neither deletes nor rolls them back; with
# no services, there is no file, so an apply doesn't make them.
sync_image() {
	local image
	image=$(tf_output deployed_image) || die "couldn't read the deployed image from the state"
	if [ -z "$image" ]; then
		rm -f deploy/image.auto.tfvars
		return
	fi
	cat > deploy/image.auto.tfvars << EOF
# Written by make deploy and make setup from the state: the image the
# services run, so that every apply keeps it. Not committed.
image = "$image"
EOF
}
