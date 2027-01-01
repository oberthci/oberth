#!/usr/bin/env bash
set -Eeuo pipefail
source hack/gate-tools.sh
gate_tools go
mkdir -p "$GOTMPDIR"

case "$1" in
    shard)
        exec bash hack/check.sh ci-shard "$CI_SHARD"
        ;;
    store-check)
        private=$(mktemp -d "$RELEASE_SHARED/store-git.XXXXXX")
        bash hack/base-image/check.sh --base "$RELEASE_BASE" --pin .oberth/pins/base-image.digest --git-out "$private/git"
        export OBERTH_TEST_GIT="$private/git/git"
        export PATH="$RELEASE_SHARED/store-tools:$PATH"
        make store-check
        ;;
    build|walk)
        candidate=$(git rev-parse HEAD | python3 -c 'import sys; print("v0.0." + str(int(sys.stdin.read().strip()[:15], 16)))')
        if [[ $1 == walk ]]; then
            exec make build-bytes VERSION="$candidate"
        fi
        make "$TARGET" VERSION="$candidate"
        if [ "$TARGET" = build-bytes ]; then
            cp "$RELEASE_DIR/oberth-linux-$(go env GOARCH)" "$RELEASE_SHARED/oberth"
            chmod 755 "$RELEASE_SHARED/oberth"
        fi
        ;;
    *)
        echo "Expected shard, store-check, build or walk." >&2
        exit 2
        ;;
esac
