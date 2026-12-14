# Own branch CI

`.oberth/build.yaml` runs the complete race suite through native Argo tasks.
Before the final build, run `bash hack/check.sh isolation` on a clean Linux commit.
All eight tests must pass with race detection; skips fail. Go events and the full
SHA are recorded under the worktree Git directory. `make check` and
`hack/rw-gate.sh` run it for every commit. Trusted overlays must exactly match
main's declared tooling, recorded with its SHA. Product edits fail; Pod rights stay.
The workflow deadline is 5400 seconds. Each test Pod has a 2700-second native
budget for one live fix and rerun. Go tests stop after 25 minutes: seven leaves
share one node, so a healthy leaf can take several times its solo duration.

Every invocation builds the product CLI and test executables from current
source in private scratch. Go's build cache shares compilation work; executable
paths are never shared across Pods or live-fix invocations. Failed compilation
can be repaired and invoked again without colliding with an earlier attempt.

The Go package inventory in `hack/ci-shards.json` must match `go list ./...`
exactly once. That file owns the package placements and partition counts.
Heavy packages use weighted test partitions; release, core and support have
separate leaves. The workflow/API leaf also runs vet and ordering, reporting
every failure. Plans/runner and other Python have separate tasks. Every partition
compares listed test names with actual starts and completions, including seeds.

Post-prepare compute Pods request 950m CPU so a larger request cannot wait
behind the race backlog. This is an admission floor, not typical CPU usage:
static checks averaged 1.534 cores locally; the unchanged 6-CPU limit allows bursts.
Test/browser memory requests remain 6Gi, build/store/lint requests 8Gi, limits 8Gi.
Seven Go Pods reserve 7 CPU / 42.875Gi including native executor overhead;
six plus one 8Gi peer reserve 7 CPU / 44.875Gi, within 7.1 CPU / 45Gi free.
Actual CPU contention and cgroup memory still require node qualification.
GOMAXPROCS=4, CHECK_P=1 and CHECK_PARALLEL=8 bound Go test concurrency.
A 1Gi memory-backed emptyDir at `/dev/shm` supports snapshot and secret tests;
its allocations count against the same 8Gi memory limit. Disk `/tmp` is capped at 6Gi.

Every leaf is a native DAG target. Build/lint are offered before the race backlog;
requests control admission, and Kubernetes may start fitting Pods in another order.
No Oberth scheduler or retry is involved.
The tests in `hack/test_check.py` and `hack/test_check_ci.py` pin runner coverage;
`pkg/argoworkflow` pins resources, source/grant admission and hold arming.
Exact-once checks reject missing/duplicated events. Retain their removal controls.

1. Host-tool tests belong to their executor: the Go build tag excludes Node/Chrome tests
   from Go Pods; the browser Go task runs their exact inventory.
   Two UI tasks partition the shared lane registry with node weights and exact coverage;
   each retains the 600-second budget, pinned tools and separate private artifacts.
   Local/landing suites stay untagged and require the tools. Missing tools and
   browser skips fail. Compile-browser builds the API example server once; both UI
   tasks copy its verified binary privately. Changed source compiles afresh.
   Font archives have fixed checksums; only regular data enters private scratch.
   No system install or package script runs. Native fixtures remove outer Oberth
   bindings through controllertest.Environment, then append explicit inputs.
   Mutation controls share writableCopy for private copies of read-only inputs.
2. Weights use execution-node receipts, including interrupted-test lower bounds.
   The Go runner fails any completed top-level test over 120 seconds, naming it
   on one line.
   Unknown tests retain weight 1. Laptop timings do not qualify node speed.
3. Independent checks use `hack/check-group.sh` to finish and report every failure.
   Inventory/tool/credential prerequisites still fail closed before dependent work.
   The Python task owns UI and docs unit checks. Store shards own migration
   release coverage, require its name in the inventory and reject a skipped check.
API tests run the previous client (`.oberth/pins/previous-client.json`) over TLS.
`hack/tools/go_tool.py previous-client` verifies its bytes; missing or bad bytes fail.
Build tests want that pin one patch before the plugin version; their failure names the
command: `VERSION=vX.Y.Z bash hack/release.sh pin-previous-client`, then commit the pin.
