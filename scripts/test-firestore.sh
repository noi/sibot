#!/usr/bin/env bash
# Starts the Firestore emulator, runs the store tests against it, and stops
# it however the tests end. Run through make test-firestore; see
# "Development" in README.md.
#
# The emulator is gcloud's if gcloud is installed, else the jar that
# `npx firebase-tools setup:emulators:firestore` downloads (FIRESTORE_EMULATOR_JAR
# names another). The jar needs Java 21 or newer (java on PATH, or JAVA);
# gcloud's current emulator 25 or newer, from PATH.
set -euo pipefail

cd "$(dirname "$0")/.."

die() {
	echo "test-firestore: $*" >&2
	exit 1
}

host=127.0.0.1
port=${FIRESTORE_EMULATOR_PORT:-8681}
pkgs=${FIRESTORE_TEST_PKGS:-./internal/store/...}
java=${JAVA:-java}

if curl -s -o /dev/null "http://$host:$port"; then
	die "something already listens on $host:$port; set FIRESTORE_EMULATOR_PORT to another port"
fi

if command -v gcloud > /dev/null; then
	start=(gcloud emulators firestore start "--host-port=$host:$port")
else
	jar=${FIRESTORE_EMULATOR_JAR:-}
	if [ -z "$jar" ]; then
		jar=$(ls "$HOME"/.cache/firebase/emulators/cloud-firestore-emulator-v*.jar 2> /dev/null | sort -V | tail -n 1 || true)
	fi
	[ -n "$jar" ] && [ -f "$jar" ] ||
		die "no emulator: install gcloud with cloud-firestore-emulator, or run: npx firebase-tools setup:emulators:firestore"
	start=("$java" -jar "$jar" --host "$host" --port "$port")
fi

log=$(mktemp "${TMPDIR:-/tmp}/firestore-emulator.XXXXXX")
# Its own process group, so stopping it also stops the java that gcloud starts.
set -m
"${start[@]}" > "$log" 2>&1 &
pid=$!
set +m
stop() {
	kill -TERM -- "-$pid" 2> /dev/null || true
	wait "$pid" 2> /dev/null || true
	rm -f "$log"
}
trap stop EXIT
trap 'exit 130' INT TERM

for _ in $(seq 60); do
	curl -s -o /dev/null "http://$host:$port" && break
	kill -0 "$pid" 2> /dev/null || { cat "$log" >&2; die "the emulator exited"; }
	sleep 1
done
curl -s -o /dev/null "http://$host:$port" || { cat "$log" >&2; die "the emulator didn't start in 60 seconds"; }

FIRESTORE_EMULATOR_HOST="$host:$port" go test $pkgs
