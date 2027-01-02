#!/usr/bin/env bash
set -Eeuo pipefail
bash hack/release.sh check
source hack/gate-tools.sh
gate_tools go
mkdir -p "$GOTMPDIR"
RELEASE_PRIVATE="$RELEASE_SHARED/signing" bash hack/release.sh prepare-signing
make release-bytes
cp "$RELEASE_DIR/oberth-linux-amd64" "$RELEASE_SHARED/oberth"
chmod 755 "$RELEASE_SHARED/oberth"
go build -p=2 -buildvcs=false -o "$RELEASE_SHARED/oberth-release" ./cmd/oberth-release
