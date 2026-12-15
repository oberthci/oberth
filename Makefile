SHELL := /bin/bash
.DEFAULT_GOAL := check
.NOTPARALLEL:
# check.sh owns concurrent lanes. On Linux CHECK_P defaults to min(nproc/3, 8)
# (at least 1); CHECK_PARALLEL=12 controls heavy tests, CHECK_SHARDS=6 the CLI.
export CHECK_P CHECK_PARALLEL CHECK_SHARDS
.PHONY: test store-check lint lint-selftest guards guards-public check dev deadcode release-bytes build-bytes static ui-check setup

setup:
	@git config merge.plan-witness.name 'Merge reviewed plan witnesses'
	@git config merge.plan-witness.driver 'python3 -I hack/plans/merge.py %O %A %B %P %S %X %Y'
	@git config merge.plan-witness.recursive binary

test store-check lint lint-selftest guards guards-public check:
	@bash hack/check.sh $@

dev:
	@bash hack/dev.sh

deadcode:
	@source hack/gate-tools.sh; gate_tools go || exit 1; source hack/steps.sh; python3 -I hack/guards/run.py deadcode

release-bytes:
	@bash hack/release-bytes.sh reproduce

build-bytes:
	@bash hack/release-bytes.sh once

static:
	@bash hack/check.sh lint
	@bash hack/check.sh guards-public
	@python3 -I hack/plans/parity.py --check

ui-check:
	@bash hack/ui-check.sh

.PHONY: rw-gate report-check git-floor prepare-git-tests
prepare-git-tests:
	@python3 -I hack/git_fixtures.py prepare

git-floor:
	@bash hack/git-floor.sh

rw-gate:
	@bash hack/rw-gate.sh "$(CURDIR)" "$(BASE)" $(GATE_FLAGS)

report-check:
	@bash hack/report-check.sh "$(REPORT)"
