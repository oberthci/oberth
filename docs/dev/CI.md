# Own branch CI

`.oberth/build.yaml` runs the complete race suite through native Argo tasks.
The workflow deadline is 3600 seconds. Each test Pod has a 2700-second native
budget for one live fix and rerun; Go tests retain their 12-minute timeout.

`prepare-tests` builds one product CLI and the race test binaries for
`cmd/oberth`, `internal/installer` and `internal/store` in `/work/shared/ci-tests`.
Their shards reuse those binaries and the signed consumers' caller overlays. Other packages
compile through the ordinary Go cache. Preparation must succeed before the
race DAG starts; no shard rebuilds a missing prepared binary.

The Go package inventory in `hack/ci-shards.json` must match `go list ./...`
exactly once. CLI has six test partitions; installer and store have four each.
Gitcache, service, argojob and workflow each have a separate package shard.
Core and support hold the remaining packages. Plans and runner tests, the
other Python suites, vet and the ordering module each have separate tasks. Every partition compares listed test names with
actual starts and completions, including examples and fuzz seed tests.

Each test Pod requests 1250m CPU and 8Gi memory, with limits of 6 CPU and 8Gi.
On a node with 7.1 CPU and 45Gi free, up to five test Pods fit together.
The release build, real-store check and linter also consume that capacity.
Requests control admission; limits permit bursts. GOMAXPROCS=4,
CHECK_P=1 and CHECK_PARALLEL=2 bound each Pod's internal concurrency.
A 1Gi memory-backed emptyDir at `/dev/shm` supports snapshot and secret tests;
its allocations count against the same 8Gi Pod memory limit.
Memory remains at the established 8Gi ceiling until whole-Pod measurements
justify a smaller reservation; process RSS alone excludes concurrent children.

The DAG lists every leaf as a target, with Python, service, argojob and gitcache
first, then CLI, store, plans and installer partitions. Argo offers targets in
this order; Kubernetes may start fitting Pods in a different order.
No Oberth scheduler, retry or increased test timeout is involved.

The Python tests in `hack/test_check.py` and `hack/test_check_ci.py` pin runner
coverage. The race suite in `pkg/argoworkflow` pins resources, targets, source
and grant admission. The exact-once checks must reject a missing or duplicated
test event. Retain the removal controls when changing the partition algorithm.
