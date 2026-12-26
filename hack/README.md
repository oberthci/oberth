# Development loop

Gates read Go and linter versions from `hack/gate-pins` and refuse mismatches before work.
The coder gate reads `PYTHON_MIN_VERSION` from `hack/gate-pins`, requires Python
3.10 or newer, and pins one compatible `python3` or versioned Python on PATH for
the whole invocation, including Go-spawned walk and contract tests. If none is
available it refuses before tests; dry-run prints the same interpreter binding.
Use that Go version on PATH. Install the pinned linter once:

```sh
export GOTMPDIR="$HOME/.cache/go-tmp"
mkdir -p "$GOTMPDIR"
source hack/gate-pins
go install -p=2 -buildvcs=false github.com/golangci/golangci-lint/v2/cmd/golangci-lint@"$LINT_VERSION"
```

Run `make prepare-git-tests` before local tests to prepare checksum-pinned,
dynamic Git 2.51.0 and 2.56.0 fixtures in the external check cache. Preparation
requires Linux, a C toolchain, make, tar and Python; zlib is built privately.
`OBERTH_TEST_GIT_FIXTURES` selects an explicit preparation directory. The cache
key covers source versions/checksums, builder, toolchain and flags. Preparation
checks every file digest before running cached Git; an invalid entry rebuilds.
Only the recorded build environment is passed to make/configure. CI imports
and exports fixtures through its existing cache seed, then copies verified
fixtures into the compiled-artifact handoff for each test lane. A committed
`.oberth/cold-cache` forces a fresh native build and refills its seed; the Go
build seed still skips both import and export for that run. The shipped server
keeps its qualified static Git.
`make check` and `make git-floor` consume the prepared fixtures offline; missing,
changed or skipped inputs/tests fail. `make git-floor` exercises the cache and
CLI at 2.51.0. Native fault controls use the selected dynamic Git, so preload
interruption tests qualify the requested version rather than the host Git.

`make test` runs race-enabled unit tests; `make lint` checks `.golangci.yml`;
`make guards` checks the declared package imports, retired words, spec references,
requirement coverage and unused code. `make check` first runs parity, plan and
check-tooling fixtures, vet (native, Darwin and qualification tags), lint and
guards, stopping on failure. Then Go tests, Python tooling fixtures and the
browser check run concurrently. Every lane is joined and any failure fails the
check. The required store test runs before the rest of the Go lane.
Full `make check` requires `bao` and `chromium` on PATH; standalone `ui-check`
continues to report its explicit browser prerequisite skip.

`make rw-gate BASE=<commit>` tests whole changed Go packages and their in-module
reverse dependencies, including test imports. Every run also tests hold and
promotion (`argojob`, `service`, `app`, `stateport` and its children), API and store
packages. Literal matches can add packages; they never narrow this set.
On macOS the gate prints one skip note for Linux-only native-helper and
`*_linux` tests; portable `argojob` tests still run. Linux requires the native
namespace checks even if the caller supplied an opt-out.
The coder gate puts every run's temporary files in a private directory under
`~/.cache/rwg/<branch>/tmp`, including Go, Python, lint and launcher scratch.
It replaces inherited `GOTMPDIR`, `TMPDIR`, `TMP` and `TEMP`, rejects cache paths
that resolve into the checkout, and removes scratch on exit. Logs remain under
`~/.cache/rwg/<branch>/logs`. Dry-run metadata uses the same external scratch
policy and removes its temporary files without keeping logs.

`CHECK_P` overrides Go package/build parallelism (default: CPU count divided by
three, at least one, at most eight). `CHECK_PARALLEL` sets `-parallel` for the
installer and command shards (default 12). `CHECK_SHARDS` sets the number of
command processes (default six). These work as environment or make variables:
`make check CHECK_P=6 CHECK_PARALLEL=12 CHECK_SHARDS=6`. An inherited
`GOMAXPROCS` remains in effect; it does not cap `t.Parallel` in the heavy packages.
The command test fixture is compiled once with the existing signing overlay,
then test names are hashed into disjoint shards. Subtests and fuzz seed corpora
stay with their parent. Benchmarks retain the ordinary `go test` behavior.
`tests run: N/N` checks actual starts and completions against that inventory.
The existing Go lane first builds one fresh product CLI for the check; command
shards, agent contracts and documentation checks reuse it. Standalone consumers
build private executables. Tests of release variants keep their explicit builds.

Each check invocation and concurrent lane has private `GOTMPDIR` and `TMPDIR`.
The Go build cache can be shared. Browser artifacts stay private. `TMPDIR` uses
a short private `/tmp/oc.*` tree so browser Unix socket names fit the platform
limit, independently of a long build scratch path.
Lint analysis persists outside check scratch under
`CHECK_CACHE_DIR/lint/<Go version>/<lint version>/<checkout hash>`; `CHECK_CACHE_DIR` defaults to
`$(go env GOCACHE)/oberth-check`. A checkout reuses its own analysis cache. An explicit
`GOLANGCI_LINT_CACHE` is retained. Temporary lint files still use `GOTMPDIR`.
`check-clock` prints stage and package wall times at the end;
command shard times are separate entries for the same package and must not be
added to estimate elapsed wall time. Logs, shard assignments and before/after
command test names remain under `.cache/check/run.*` (`CHECK_ARTIFACTS` changes
the parent directory); scratch is deleted after all lanes finish.
The own-CI container's RuntimeDefault seccomp may refuse private namespaces.
Private user/mount/PID hold tests and `TestCLIAndMCPLeasesWithPodHostname`
(user/UTS) report only EPERM/ENOSYS namespace skips through the shared
`testwait.NamespaceUnavailable` rule. Other launch errors fail. `make check`
and the Linux landing gate require these tests with
`OBERTH_REQUIRE_HOLD_NAMESPACES=1`; namespace refusal then fails instead of skipping.
Composed secret delivery runs in private directories and also through the real
product entry at `/work/src`; only the latter uses the shared namespace rule.
Both assert store outage, source reads, cleanup and command outcome.
Node/Chrome Go tests run in the pinned browser executor in own CI. Default
local and landing suites include them and fail if either tool is missing.

Lint defaults to the pinned `hack/lint-tool.sh`; `GOLANGCI_LINT` overrides it with an executable matching the pin. `make lint-selftest`
checks budget boundaries and refusals in disposable modules under `GOTMPDIR`.
Tests are exempt from function length only; standard error handling is allowed.
There is no lint baseline.

`make dev` builds incrementally in the development VM, pushes to its local
registry, upgrades next-dev and waits for `/healthz`, printing elapsed times.
To replace the placeholder, change `DEV_MAIN_PATH` from
`./hack/devloop/placeholder` and `DEV_CHART_PATH` from
`hack/devloop/placeholder/chart`; the chart accepts `image` and reports readiness.

Run the merge gate with the pinned linter and the external names policy:

```sh
GOLANGCI_LINT=/path/to/golangci-lint \
OBERTH_TEST_GIT=/path/to/packaged/git \
OBERTH_TEST_GIT_FIXTURES=/path/to/prepared/native-git \
OBERTH_GUARDS_NAMES_FILE=/path/outside/the/repository/names.txt \
bash hack/gate.sh main
```

`hack/gate.sh <branch>` requires the branch to contain current main and verifies
commit identities/messages against repository Git configuration. It runs main's
complete plans bundle and
Makefile, shell/Python tooling, tool modules, lint configuration and version pin in a detached
VM worktree capped at six CPUs and 7681 MiB. The verdict records both the tested HEAD and frozen TOOLING HEAD. It lists tooling changes on one
verdict line for review, and runs `make lint-selftest` only when tooling changed.
When tooling or plans change, a second detached worktree also runs the branch's
own check and parity. The external names policy is required, existing parity
cannot be removed, and the container has an 80-minute deadline plus kill grace.
Main must contain the tooling first; its initial installation needs review.
Base-image scripts, Python tests and Dockerfile logic come from main. Input locks,
patches and their pins stay from the branch and are checked by main's tests.
Every added path under `hack/`, including renamed files, is listed and removed
from the trusted checkout. The branch check receives those additions.
Added Python files in root packages and added `.pth` files are listed too.
Trusted Python entries and their child
commands use isolated mode, so branch-root modules and Python environment paths
cannot replace the interpreter's runner or imports. Plan helpers load by their
restored file paths; discovery adds the restored test directories.
The product keeps the branch's module files for tests, vet, lint and UI builds.
The gate copies main's module pair outside that checkout and passes it through
`OBERTH_TOOLS_MODFILE`. Guard, names, plan and self-test tool builds use that
explicit `-modfile`, with `GOWORK=off` and readonly dependencies. Trusted Go
commands keep the installed compiler with `GOTOOLCHAIN=local`. Standalone
tools use the current checkout's module pair. Lint and deadcode retain their
own tool modules. They build with explicit readonly flags in private module
directories without vendor data, then run those binaries in the product tree.
Each process reuses its built binary and deletes private files on normal exit.
CLI entries also terminate child groups and clean up on SIGINT/SIGTERM.
Vendor changes are listed alongside module and workspace changes, including
`go.work.sum`. The separate branch check uses its own module files and workspace.
The Go image pinned in `hack/devloop/Dockerfile` must already be present in the
development VM. Python, Git and SSH are included in that image. Missing tools
belong in the VM image bootstrap, rather than an interactive container change.
The names policy is checked on the branch snapshot before the VM starts and
stays outside both checkouts. A temporary container copy supplies both VM check
phases and is removed with the container.
The packaged Git must match main's architecture-specific qualification hash.
Prepare the native fixtures with `make prepare-git-tests` in the pinned Linux
executor before the gate. Each check verifies its private bundle and selects
its dynamic Git through `OBERTH_TEST_GIT`; the gate downloads no fixtures.
When the candidate changes the fixture builder, supply its separately prepared
bundle through `OBERTH_GATE_BRANCH_GIT_FIXTURES`. PATH keeps the image's Git and
HTTPS helper for tests that need them.
The root container drops `DAC_OVERRIDE` so filesystem permission tests observe
mode bits; its cache and scratch files remain owned by that container user.
Its private names-policy copy is owned by that user and retains its file mode.

The gate prints wall seconds for resolve, tooling, history, names, prepare,
check, parity and cleanup. Tooling changes also run the timed lint self-test.
`check-and-parity` includes the container phases; do not add both to the total.
Present parity runs its full corpus. Absent parity prints one pending line.
Install and walk each report that they were not run; they need a live environment
and are separate from this source check, whether or not `cmd/oberth` exists.
The branch stays untouched. The container, its private compiler scratch and
host bundles are removed after success or failure. The gate creates no cluster
namespace and builds or pulls no image.

Caches are shared across worktrees. Host defaults remain
`GOCACHE=$HOME/.cache/go-build` and `GOMODCACHE=$HOME/go/pkg/mod`, respecting account
overrides. Scripts default `GOTMPDIR` to `$HOME/.cache/go-tmp` on disk; scratch files
and bundles use it through `TMPDIR`. Go builds use at most two package workers.
Image builds share VM cache IDs `oberth-go-build` and `oberth-go-mod` at
`/go/cache` and `/go/pkg/mod`. Gate containers use VM volumes
`oberth-dev-go-build`, `oberth-dev-go-mod` at the same paths. `/go/tmp` belongs to
the disposable container. `GATE_CACHE_PREFIX` changes the two gate volume names
to `<prefix>-go-build` and `<prefix>-go-mod`; use a fresh prefix for a cold run,
reuse it for a warm run, then remove only those measurement volumes. Build and
module caches persist intentionally; scratch does not. Each cache family
retains its own storage.

Measured product gate, 2026-11-23, on main `b56563d5` and branch snapshot
`d2d3707a`, in the development VM (6 CPUs, 10 GiB). The real gate used six CPUs,
`GOMAXPROCS=6`, Go 1.26.10, linter 2.12.2 and the qualified Git 2.56.0.
Both checks ran the complete race suite with `-count=1`; make was not stubbed.
Build and module volumes were reused after environment preflights. This is a
warm-cache measurement; tests themselves were rerun.

| Phase / observation | Measured |
| --- | ---: |
| Verdict | PASS |
| Resolve / tooling / history, each | 0 s |
| Names | 4 s |
| Prepare | 2 s |
| Trusted check, complete | 1576 s |
| Trusted Go race suite, within check | 1360 s |
| Lint self-test | 5 s |
| Parity, target absent | 0 s |
| Branch check, complete | 1478 s |
| Branch Go race suite, within check | 1265 s |
| Branch parity, target absent | 0 s |
| Container phases including startup | 3061 s |
| Cleanup | 1 s |
| Total | 3068 s |
| Peak container cgroup memory, including file cache | 7.501 GiB |
| Sampled OOM kills | 0 |
| Host one-minute load, range | 4.33–26.22 |
| Host five-minute load, range | 7.92–18.72 |

The chosen CPU limit is **six**, the measured passing configuration, with
matching `GOMAXPROCS`. The outer deadline is **4800 seconds (80 minutes)**:
3061 seconds plus 50% reserve, rounded up to five minutes. This supplies
56.8% headroom over the observed container phases. The passing measurement
used a 7200-second ceiling; its elapsed time is below the final deadline.
Each Go package retains its 20-minute limit. Two such limits total 40 minutes
inside the outer 80-minute budget. The longest measured package was the CLI
at 733 seconds; the installer took at most 678 seconds across the two checks.

The container retains its **7681 MiB** memory cap. Kernel `memory.peak`
includes charged file cache; samples were taken every ten seconds. The run
reclaimed cache at the cap without an OOM kill. Check and Go-suite rows are
nested timings and must not be added together. The container and host scratch
were removed; shared build and module caches remain.

This measures the source gate. The parity target was absent, the browser check
reported its missing-browser skip, and install and walk reported that they were
not run. The complete log is `trains/out/cx-1799-r2.gate.log.txt` beside the task
report outside this repository.

`make ui-check` runs the real embedded UI in an installed headless browser,
including burst bounds, action races, browser lifecycle, authentication and
all twelve visual captures. It uses the test-only example server on an
allocated loopback port; the product binary has no fixture mode or new
runtime dependency. The checker drives the browser over its DevTools pipe
(`--remote-debugging-pipe`). Set `OBERTH_UI_ARTIFACTS` to choose the output directory.

`make check` includes this target's checker. On hosts or merge-gate VMs
without `chromium` on PATH it prints `ui-browser: SKIPPED` with the reason.
Example server compilation has a 600-second limit. Browser checks have a
720-second hard limit (`OBERTH_UI_LIMIT`) and a 600-second completion budget.
A page has five seconds to become ready after its document arrives; failures
identify the stalled step. A document that takes longer than five seconds to
arrive is reported once, and only the suite limit ends that wait.
Artifacts default to the ignored `.cache/webui/` directory; set
`OBERTH_UI_ARTIFACTS` to choose another destination.
When the browser exists, missing checker tooling or any failed assertion
fails the gate; successful runs print `ui-browser: PASS`. The VM merge log
therefore records whether pixels and browser behavior were exercised. The
browser-check scripts are part of the trusted tooling bundle and must land
on main before that merge gate can use them. No tools are installed by the
check, and no native cluster walk is claimed by the fixture server.

Removal controls (`hack/webui/*-controls.mjs`) that a unit decides run with the units; those that need a browser or Go are run by the reviewer of a page change, for the touched file: `node hack/webui/<list>-controls.mjs [name...]`.

Inventory regeneration also requires an external source-map JSON file, supplied
with `--source-map <file>` or `OBERTH_PARITY_SOURCE_MAP`. It contains the reference
`aliases`, `public_replacements`, `client_paths` and `source_folders`; keep their
source-specific values outside this repository. The portable `--check` needs no
source map. To run the pinned-source regression, supply the source map together
with `OBERTH_PARITY_REFERENCE` and `OBERTH_PARITY_REWRITE`.

Agent-host policy uses `host:fixture-host` in the external names file; unmarked entries
remain unconditional literals. `hack/guards/host_paths.json` scopes host naming to plugins,
the derived root marketplace file, and the `Agent plugins` install section in the named docs.
Contributor credit has no plugin exception; commit and tag metadata also has no host exception.

# Capacity observation

`python3 -I hack/observe.py collect --namespace <runs> --node <node> --samples 240 --interval 30`
emits sanitized JSONL from ordinary traffic using GET only. Run with `umask 077`
and redirect into a private local file. Include the control namespace and each
child Job/VM namespace with another `--namespace`; use the read-only operator context.
It never reads credential files itself or creates runs. It invokes kubectl with
fixed GETs: 10s request, 15s read, 32 MiB/read and combined frame; children are reaped.
`project` consumes raw JSONL frames on stdin with `observed_at`, Kubernetes List
objects `pods`, `workflows`, optional `owners` (Jobs/VMIs), `events`, a `node`
object and kubelet `stats/summary` as `stats`. `summarize` reads projected JSONL, ≤32 MiB/line.
Oversize frames emit small omission records. Output ≤samples × 32 MiB (8640 max: 270 GiB).
Raw commands/env/messages stay private; UID joins retain final Pod/helper requests/limits;
unknown children stay in the coverage denominator. Resources have a stable digest.
Missing reads/requests, numeric CPU/working-set/rootfs/log usage, peaks and throttling
stay explicit; so do absent Pod ephemeral bytes and each claim's volume bytes.
Zero is measured. Filesystem counters overlap; keep external directory/PVC bytes separate.
Record external five-minute PVC samples and control readiness/API latency beside
these observations. Keep cache state, largest-input coverage and config/repo
versions with the evidence; no collector infers cache state from resource usage.
Require 20 complete same-revision executions per family including cold cache and
largest inputs, 99% run-Pod UID/spec joins, and measured peak/throttle coverage
before proposing smaller requests. Counts here are observations, never complete
executions or a sizing recommendation. Existing historical cross-revision samples
cannot justify resizing. Missing/idle traffic leaves qualification unmeasured.

# Native ordering

The chart installs release, promotion, qualification and lint
classes by default. Explicit values can replace them with `--run-priorities '{"release":30000,"promotion":20000,"qualification":10000,"lint":0}'`.
Choose native Workflow `priority` and
`podPriorityClassName` together: release `30` / `oberth-run-release`,
promotion-critical `20` / `oberth-run-promotion`, qualification `10` /
`oberth-run-qualification`, lint `0` / `oberth-run-lint`.
Admission resolves these Workflow aliases to `oberth-run-<installation-namespace>-<tier>`.
These classes are
non-default and nonpreempting, below the protected control class. Argo orders
workflows waiting for its cap; Kubernetes orders feasible pending Pods.
Unclassified entrypoints default to lint; choose higher tiers explicitly in templates.
The shipped build and release templates choose qualification and release aliases with
Workflow priorities 10 and 30, so both Pod and Workflow ordering work in any installation namespace.
Credentials and caller urgency do not choose a tier. Template `priorityClassName` remains a deliberate leaf override.
Mismatches and custom references are advisories; verify custom classes yourself.
For measured fan-out candidates, start with a ceiling of 2; preserve intentional
`parallelism: 1` and correctness locks. Admission never rewrites these fields.
Equal-class Workflows use native creation-time/key ordering. Pod backoff and
feasibility prevent a strict FIFO guarantee. Shared-namespace fairness is best
effort: sparse-repo progress in a bounded burst does not prevent starvation
under sustained higher-priority traffic. No per-repo locks or fairness timer.
Run PriorityClasses carry Helm's keep policy so rollback retains classes used by
admitted Workflows. After uninstall, remove them only after those Workflows and
their Pods finish. Control-class exclusion remains the existing native quota.
The [capacity sampler](#capacity-observation) reports missing measurements and
makes no sizing change.

For native ordering qualification, the root Go tests exercise the pinned Argo
throttler/controller. `go -C test/ordering test -race -count=1 ./...` separately
exercises real Kubernetes v1.35.7 queue-sort and preemption plugins, matching the
product's Kubernetes library line. It has no product dependency or live cluster
client. This component check is not production v1.37.2 scheduler qualification:
backoff, changing feasibility and full control recovery remain unmeasured.
