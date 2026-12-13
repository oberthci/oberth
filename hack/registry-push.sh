#!/usr/bin/env bash
set -Eeuo pipefail
fail() { printf '%s\n' "$@" >&2; exit 1; }
[[ $(stat -f -c %T /run/private) = tmpfs ]] || fail 'Registry scratch is not memory-backed.' 'Mount /run/private as a Memory emptyDir, then rerun the release.'
key=${OBERTH_SECRETS_DIR:-}/oberth/data/release/registry-key
[[ -n ${OBERTH_SECRETS_DIR:-} && -s $key ]] || fail 'Registry key is missing.' 'oberth secret put --file .oberth/release.yaml --step release-images-pushed oberth/data/release/registry-key'
trap '[[ ! -d $DOCKER_CONFIG ]] || find "$DOCKER_CONFIG" -depth -delete' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
"$RELEASE_SHARED/oberth-release" registry-login --key-file "$key" --dir "$DOCKER_CONFIG" --registry "$RELEASE_REGISTRY_HOST"
unset OBERTH_SECRETS_DIR
for image in oberth oberth-source-plugin; do
    "$RELEASE_SHARED/oberth-release" registry-push --dir "$DOCKER_CONFIG" --layout "$RELEASE_DIR/$image.oci" --target "$RELEASE_REGISTRY_HOST/skipopsmain/oberth/$image:$VERSION"
done
