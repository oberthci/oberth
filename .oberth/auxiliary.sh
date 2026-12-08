#!/usr/bin/env bash
set -Eeuo pipefail
python3 -I .oberth/source.py
bash hack/check.sh auxiliary
source hack/steps.sh
run python3 -I -m unittest discover -s agent -p test_guidance.py
run python3 -I -m unittest discover -s .oberth -p test_gate.py
run go test -count=1 -timeout=10m ./internal/api -run Budget
