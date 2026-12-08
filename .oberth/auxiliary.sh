#!/usr/bin/env bash
set -Eeuo pipefail
source hack/steps.sh
run go vet ./...
run go vet hack/checkfixture/main.go
run env GOOS=darwin GOARCH=arm64 go vet ./cmd/oberth/... ./internal/client/... ./internal/installer/... ./agent/...
run go vet -tags base_image_qualification ./internal/sshserver ./cmd/oberth-release
for suite in 'hack:test_history.py' 'hack:test_gate.py' 'hack:test_ui.py' 'hack:test_docs.py' 'hack/guards:test_*.py' 'hack/train:test_*.py' 'hack/base-image:test_*.py' 'hack/plans:test_*.py' 'hack:test_check*.py' 'agent:test_guidance.py' '.oberth:test_gate.py'; do
    run python3 -I -m unittest discover -s "${suite%:*}" -p "${suite#*:}"
done
run go test -count=1 -timeout=10m ./internal/api -run Budget
