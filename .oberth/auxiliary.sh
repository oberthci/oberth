#!/usr/bin/env bash
set -Eeuo pipefail
python3 -I .oberth/source.py
source hack/steps.sh
product=$(mktemp -d "$GOTMPDIR/product.XXXXXX")
trap 'find "$product" -depth -delete' EXIT
export OBERTH_CLI="$product/oberth"
run go build -p=1 -o "$OBERTH_CLI" ./cmd/oberth
chmod 0555 "$OBERTH_CLI"
bash hack/check.sh auxiliary
run python3 -I -m unittest discover -s agent -p test_guidance.py
run python3 -I -m unittest discover -s .oberth -p test_gate.py
run go test -count=1 -timeout=10m ./internal/api -run Budget
