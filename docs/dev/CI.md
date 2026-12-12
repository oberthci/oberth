# Own branch CI

`.oberth/build.yaml` runs the complete race suite through native Argo tasks.
The workflow deadline is 3600 seconds. Each test Pod has a 2700-second native
budget for one live fix and rerun; Go tests retain their 12-minute timeout.

Every invocation builds the product CLI and test executables from its current
source in private scratch. Go's build cache shares compilation work; executable
paths are never shared across Pods or live-fix invocations. Failed compilation
can be repaired and invoked again without colliding with an earlier attempt.

The Go package inventory in `hack/ci-shards.json` must match `go list ./...`
exactly once. CLI has ten test partitions; installer has four and store has eight.
Gitcache, service, argojob and workflow each have a separate package shard.
Core and support hold the remaining packages. Plans and runner tests, the
other Python suites, vet and the ordering module each have separate tasks. Every partition compares listed test names with
actual starts and completions, including examples and fuzz seed tests.

Each Go test Pod requests 950m CPU and 6Gi memory, with limits of 6 CPU and 8Gi.
On a node with 7.1 CPU and 45Gi free, up to seven test Pods fit together.
The release build, real-store check and linter also consume that capacity.
The root targets offer build/lint before the race backlog; seven test requests
total 6.65 CPU and 42Gi, leaving room for native overhead.
The browser requests 2 CPU / 6Gi and keeps the 6 CPU / 8Gi limit, preserving
the UI suite's measured two-core budget; five Go Pods can share its node.
Requests control admission; limits permit bursts. GOMAXPROCS=4,
CHECK_P=1 and CHECK_PARALLEL=8 bound each Pod's internal concurrency.
A 1Gi memory-backed emptyDir at `/dev/shm` supports snapshot and secret tests;
its allocations count against the same 8Gi Pod memory limit.
The 8Gi ceiling remains. Reservations use sampled aggregate process RSS with
headroom; final qualification must measure cgroup memory, including tmpfs.

The DAG lists every leaf as a target, with Python, service, argojob and gitcache
first, then store, CLI, plans and installer partitions. Argo offers targets in
this order; Kubernetes may start fitting Pods in a different order.
No Oberth scheduler, retry or increased test timeout is involved.

The Python tests in `hack/test_check.py` and `hack/test_check_ci.py` pin runner
coverage. The race suite in `pkg/argoworkflow` pins resources, targets, source
and grant admission. The exact-once checks must reject a missing or duplicated
test event. Retain removal controls when changing the partition algorithm.

1. Host-tool tests belong to their executor: the Go build tag excludes Node/Chrome tests
   from Go Pods; the mandatory `browser` task runs their exact inventory with
   pinned Go, Node and Chrome, followed by the complete UI browser suite.
   Its compiler cache is separate from the Go executor cache.
   Font archives have fixed checksums and supply only regular data in private
   scratch; no system install or package script runs. Missing tools and skipped
   browser tests fail.
   Local and landing gates use the full untagged suite and require those tools.
   `test_check_ci.py` pins current-source rebuilds, recovery and both inventories.
   Native fixtures use `controllertest.Environment` to remove outer Oberth
   bindings, then append only fixture inputs; armed-outer-step tests pin it.

2. Store weights use execution-node receipts, including interrupted-test lower bounds.
   Tests over 120 seconds get a leaf alone; target eight minutes within the 12-minute limit.
   Unknown tests retain weight 1. Laptop timings do not qualify node speed.
