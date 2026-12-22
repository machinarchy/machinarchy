#!/bin/sh
# Runs the pinned executor release against a real systemd host: builds the
# test image (Debian with systemd and OpenSSH) and runs the systemd-tagged
# tests, which start a privileged container. Needs Docker.
#
# MACHINARCHY_EXECUTOR_DIR is the directory of the pinned builds. Without it
# they are copied out of the server image MACHINARCHY_SERVER_IMAGE, or out of
# the Dockerfile's "executors" stage, built from this checkout.
set -eu
cd "$(dirname "$0")/../.."
image=${MACHINARCHY_SYSTEMD_IMAGE:-machinarchy-systemd-test:local}
docker build -q -t "$image" test/systemd >/dev/null
if [ -z "${MACHINARCHY_EXECUTOR_DIR:-}" ]; then
	source=${MACHINARCHY_SERVER_IMAGE:-}
	directory=/usr/local/lib/machinarchy/executors
	if [ -z "$source" ]; then
		source=machinarchy-executor-source:local
		directory=/executors
		docker build -q --target executors -t "$source" . >/dev/null
	fi
	copied=$(mktemp -d)
	container=$(docker create "$source")
	trap 'docker rm "$container" >/dev/null; rm -rf "$copied"' EXIT
	docker cp "$container:$directory/." "$copied"
	MACHINARCHY_EXECUTOR_DIR=$copied
fi
MACHINARCHY_EXECUTOR_DIR=$MACHINARCHY_EXECUTOR_DIR MACHINARCHY_SYSTEMD_IMAGE=$image \
	go test -tags systemd -count=1 -timeout 600s -v ./test/systemd/
