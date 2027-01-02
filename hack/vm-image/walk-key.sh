#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
mkdir -p walk-key
ssh-keygen -q -t ed25519 -N "" -f walk-key/id_ed25519
python3 "$(dirname "$0")/cloud_init.py" --public walk-key/id_ed25519.pub > walk-key/cloud-init
