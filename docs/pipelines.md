# Write a pipeline
A pipeline is an Argo Workflow: `.oberth/build.yaml` runs CI; `.oberth/release.yaml` runs releases.
See the [admission boundary](security.md#the-six-things-oberth-protects) and
[source delivery](#source-is-explicit-and-private-to-each-step).
## Start with a complete file
Prepare a starter before connecting:
```sh
oberth init
oberth validate .oberth/build.yaml
```
Replace the starter's success message with tests; it fetches no source. `init` refuses overwrites.
`--force` allows overwrites; `--release` only selects `.oberth/release.yaml`, adding no publication.
`validate` connects to no server: it runs push admission with placeholders, reporting refusals in
file/field order. “Not checked offline:” lists unverified live facts and check commands;
needs alone exit 0, refusals exit 1. `-o json` returns `refusals` and `needs`. Never define reserved
parameters. After [connecting](../README.md#first-green-build), use `check` for live verification:
```sh
oberth check --local .oberth/build.yaml
```
This uses server repository context and grants. Bare `oberth check` checks the server-resolved
revision, ignoring local edits. Neither starts a run or proves images/source are fetchable. See
[releasing](releasing.md#release-your-project) for release selection.
Run an optional committed workflow explicitly:
```sh
git push oberth HEAD:refs/heads/walk -o oberth.run=1 -o oberth.file=.oberth/walk-vm.yaml
```
Clean repo-relative paths use CI admission, exact file/step grants, source retention and capability
checks. Missing files refuse the push. Reruns retain the file; nothing selects it automatically.
Tags and release route files refuse this option: releases require admin tags. Selected-file runs
never publish their branch to the forge, replace `build.yaml` promotion evidence or clear its CI
issues. Offline `validate` treats only `.oberth/release.yaml` as a release; other files are CI.

| File | Copy to | Shows |
| --- | --- | --- |
| [Build](examples/build.yaml) | `.oberth/build.yaml` | Source and a quoted stamped parameter |
| [Cache](examples/cache.yaml) | `.oberth/build.yaml` | An explicitly granted existing claim |
| [Pinned source](examples/pin.yaml) | `.oberth/build.yaml` | Another repository's exact commit |
| [Release](examples/release.yaml) | `.oberth/release.yaml` | Named secret delivery |

Replace fixture images and pinned repository/commit values with your own, and configure required
grants before pushing. The examples supply no images, repositories, claims or credentials. Build
images need `sh`, `git`, `tar` and standard file tools; the release image also needs `oberth`.
Replace the archive command with your tests or publisher. Scratch archives are not uploaded.
## Source is explicit and private to each step
A source-consuming step declares an input artifact (`source` in the examples): plugin `oberth`,
key `{{workflow.parameters.oberth-source}}`, configuration `{"version":1,"kind":"main"}`,
path `/work/src`, mode `0755`. Oberth supplies the key; never define reserved `oberth-*` parameters.
`main` is the primary repo at its admitted commit, not the default branch.
`/work/src` working directories need this input unless an authored volume supplies it.
Symbolic links and submodule entries are not delivered. Later branch changes cannot alter source.
Each step has a private copy, pins included. Committed files are read-only; writes stay in that Pod.
Undeclared outputs disappear. The build archive uses temporary `emptyDir` storage. Git's
`safe.directory=/work/src` trusts the owner without changing permissions. Oberth adds it for
main-source steps, retaining your settings. Pins receive no hook.
Explicit per-command configuration is portable. Pins (kind `pin`, full producer repo and commit on
its default history) arrive under `/work/sources/<name>` without `.git`. Admins allow each pair,
including a repo's own older commits, with
`oberth access allow --kind source-pin <consumer> <producer>`; refused pushes print the exact pair.
## Pass refs as data
Refs can contain shell syntax. Pass parameters through env or separate arguments; quote variables.
Never interpolate parameters into shell program text. The example passes stamped `oberth-trigger`
through `env` as `TRIGGER`; it is not a branch-name parameter and never becomes shell source.
## Ordering, retries and deadlines
Use Argo steps, DAG dependencies, retries and `activeDeadlineSeconds`. Semaphores are refused.
A parameterized step `activeDeadlineSeconds` runs under Argo without a hold. Other eligible steps
can still be held. Use a literal number of seconds to allow a hold on that step.
Use resource requests and affinity for capacity; use repository mutexes for exclusive access.
Use literal `upstream/org/repo/lock` for your repository, e.g. `forge/team/app/publish`.
Namespaces must be omitted, including in defaults and shared/inline templates; names stay unchanged.
Large requests can wait behind smaller steps; lower the request or run fewer at once. Oberth adds
no queue. Reruns are new runs, retries are step attempts; a hold follows the last failed attempt.
Memory limits are bounds; check OOM/eviction. `oberth lock status`: holders, waiters, `stale` runs.
The single run cap is Argo `parallelism`; [CPU sizing](../hack/capacity/README.md#node-tuning).
[Native priority classes](../hack/README.md#native-ordering) are advisory: any repository may choose
one; they never preempt. `podPriorityClassName: oberth-run-<tier>` resolves per installation.

Holds end as **released**, **expired**, **cancelled**, **resumed, passed**, **resumed, failed** or
**failed** (hold lost). **Resumed** awaits a result. A claim, exec, patch or resume opens a hold;
**opened** counts add log looks. Notice applies before opening, then assist or a claim's estimate.
Use the claim answer's end; [hold lists have no lag bound](operations.md#wait-retry-and-assist).
Only server waits pause idle time within the 4h cap from the first failure. Native deadlines run on.
Both windows extend only the armed Pod, which keeps its CPU. Allow the longest step deadline, both
windows and late starts. Offline `validate` uses 5m/30m; live `check`, server windows. Advice only.
## Cache and outputs
Even existing claims such as `build-cache` need an administrator grant. Copy the refusal's command:
```sh
oberth access allow --kind pvc --tier ci 'forge/team/app' 'build-cache'
```
Mount caches away from source and point tools there; branch code can poison them. Use separate
release claims, `volumeClaimTemplates` for per-run storage, and dependencies to order writers.
Patch-only holds retain writable shared-cache claims until Pod exit. With ReadWriteOnce storage,
other runs' Pods on other nodes can wait throughout the hold; release it or use per-run claims.
Claim nodes fit each step and required selectors/affinity. "no node fits workspace steps" names
step, node, request and allocatable; lower requests or ask an administrator for a fitting node.
If a fitting node set holds all bound volumes, every Pod goes there, even without mounts. Each step
is checked alone. Bound claims one step mounts need a common fitting node; a lone claim
needs a fitting node. Otherwise: "bound volumes have no fitting node", naming claims/volumes/nodes.
Correct bindings or use a common fitting node. Unpinned claims and per-run templates pin nothing;
steps may use different nodes. A local per-run claim can split a run: the first unschedulable
observation fails step and run with "volumes bound to different nodes", naming volumes/nodes.
Bound claims without healthy nodes: "workspace node inventory unavailable". Unreadable claims/PVs
also refuse for that moment: push, rerun, resume, held commit, schedules and `oberth check`.
Without bound claims, missing node data omits placement; offline checks omit it. Allocatable is not
free: waits name pinned node, request and allocatable. Proven shortages with no Oberth Pod to free
room fail at once: "volume node <resource> unavailable". No reservation, scheduling, queue or retry.
Snapshots omit later nodes; replacements may leave none. Schedules pin nodes at startup/repo sync.
Resume/held commit keep placement; terminal resume keeps its Workflow and placement.
## Secrets and identity
Declarations request authority; only an administrator grants it for an exact repo/file/step. Branch
builds cannot select release accounts through YAML, account names or release parameters. A step
lists the store paths it reads in its own template annotation `oberth.ci/secret-paths` (the release
example: `release/signing-key`) and calls `oberth secretstore exec -- <command>`. Oberth supplies
`/run/oberth/bin/oberth` (`command: [oberth, ...]` resolves there), the token, address and CA.
The program is pinned; no download or authored projection is needed. Secret files stay in memory.
A step that consumes a projected identity token itself declares that projection and needs its own
exact audience grant. Use one read-only main-container mount at a path of its choice and a lifetime
of 600 through 3,600 seconds. When this grant is missing, admission prints its exact command:
```sh
oberth access allow --kind identity --audience 'publisher' \
  'forge/team/app' '.oberth/release.yaml' 'publish' 'identity'
```
An administrator checks the refusal's repo, file, step, path and audience, then runs its command. A
step uses one store account and gets only paths it declares and is granted; a Workflow-wide list is
refused. If any secret grant names the step, each path needs a named grant; `*` fills no gap. A `*`
grant is one store account for the whole file: grant steps that must be kept apart by step name, as
the release guide does. A step with a secret grant cannot be held for inspection.

`oberth secret put` grants the named step access first, then stores the value, in one command. The
administrator supplies the value on standard input, never in command arguments:
```sh
oberth secret put --repo <repo> --file .oberth/release.yaml --step release-secret-reaches-step \
  release/signing-key < <value-file>
```
Use the administrator profile for that command. The command prints:

- Success: `Secret access granted.` then `Secret stored for the approved step.`
- Storage refused: `Secret access granted.` then `Secret not stored.`
  The error gives the reason and remedy. Storage failure does not revoke the grant.
- Grant refused: `Secret access not granted; secret not stored.`
  The error gives the reason and remedy; no storage request follows.

A lost reply leaves the outcome unknown; inspect the grant and stored state before retrying. Static
store rules let the server write values; each step reads only its own prefix. Inspect and revoke
through [grant operations](operations.md#grants-and-secrets).
## Kubernetes resources and virtual machines
Ordinary containers need no capability grant. A resource beyond `cpu`, `memory`, `ephemeral-storage`
and `hugepages-*` (e.g. `devices.kubevirt.io/kvm`) is a host device: it needs the `--kind device`
exact grant for its named step. Resource templates need an administrator-approved capability:
namespace, executor account, kind and allowed actions. Copy [resource.yaml](examples/resource.yaml)
to `.oberth/build.yaml` and [resource-capability.json](examples/resource-capability.json) to
`resource-capability.json`. The build makes a ConfigMap in `build-resources`; its capability allows
only `create` there with account `resource-writer`. The cluster administrator creates that namespace
and the separate account in the pipeline namespace with ConfigMap RBAC for `build-resources`.
Granting creates neither namespace, account nor RBAC. As Oberth administrator, approve and inspect:
```sh
oberth workflow capability grant --repo <repo> \
  --capability "$(cat resource-capability.json)" --reason 'Create build notes'
oberth workflow capability get <repo> --json
```
Admission selects the account; do not author `serviceAccountName`. After the example, the cluster
administrator deletes the generated `build-note-` ConfigMap. Owner references cannot clean up across
namespaces; use exit handlers there. A capability over a Pod-creating kind (Pod, Job, virtual
machine) runs any Pod in that namespace, bounded only by its Pod Security and the account's RBAC;
Oberth's own namespaces are never a target. Never bypass refusals with branch infrastructure keys.
## Build tags and release tags
Ordinary tags select `.oberth/build.yaml`; semantic versions such as `v0.1.0` select
`.oberth/release.yaml` from default history. Ambiguity refuses. Follow the
[project release steps](releasing.md#release-your-project) for eligibility and publication.
## Plans and budgets
The admitted plan is immutable, in run order. Pending entries exist before Pods start; retries stay
attempts of one logical step. Dynamic placeholders represent unresolved expansion, so `step_count`
is a lower bound while `steps_planned_exact` is false. Observations expand the display, not the
plan. Pipeline files have a 1 MiB limit; submitted source-consuming Workflow specs have a 512 KiB
limit. Display plan limits: 2,048 entries / 1 MiB; excess expansion collapses to dynamic
placeholders. These plan budgets do not limit native fan-out or refuse admission for expansion. The
server reserves at least 1,856 MiB of source-delivery scratch, separate from step storage. Pushes
allow 256 refs and a 1 GiB pack by default (`server.runtime.receive_max_input_bytes`).
## CI issues
Failing default-branch pushes and schedules open or update CI issues; a newer pass closes them.
Other branches and tags open none. A passing promotion run, or a delivered fast-forward's tested
run, counts as the default branch; a failed one changes nothing. Assisted, cancelled, restart-cut or
evicted runs are no evidence. Never change stored run state. Owners close manual issues.
