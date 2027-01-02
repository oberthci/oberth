# Write a pipeline
A pipeline is an Argo Workflow: `.oberth/build.yaml` runs CI; `.oberth/release.yaml` runs releases.
See the [admission boundary](security.md#the-six-things-oberth-protects) and
[source delivery](#source-is-explicit-and-private-to-each-step).
## Start with a complete file
Run `oberth init`, then `oberth validate .oberth/build.yaml`. Use `init --force` to overwrite.
`init --release` writes [the release file](releasing.md#release-your-project) without publishing.
Only `.oberth/release.yaml` validates as a release. `oberth validate -o json` lists `refusals`
(exit 1) and `needs` (alone exit 0). `validate --effective` shows local templates after
merging `templateDefaults` (`effective` in JSON). [Connect](../README.md#first-green-build) and
check grants with `oberth check --local .oberth/demo.yaml`. Omit `--local` for committed YAML.
Push runs and checks warn if a directly invoked source script is missing or lacks execute bits.
```sh
git push oberth HEAD:refs/heads/walk -o oberth.run=1 -o oberth.file=.oberth/walk-vm.yaml
```
In `.oberth/schedule.yaml` set `file: .oberth/demo.yaml`. Only `spec.templates` can use `{{...}}`.
Keep `templateDefaults` literal. Run `oberth validate --schedule daily .oberth/demo.yaml`.
Reruns keep the repo path. CI retains source and checks capabilities and file/step grants.
Missing files, tags and releases refuse selection. Optional files cannot publish refs, replace
build evidence for promotion or change build issues.
Start `.oberth/build.yaml` from [build](examples/build.yaml), [cache](examples/cache.yaml) or
[pin](examples/pin.yaml). Use [release](examples/release.yaml) for `.oberth/release.yaml`.
Set images, pins, claims and grants. Build needs `sh`, `git`, `tar` and file tools. Release needs
`oberth` too. Replace the archive command with your tests or publisher.
## Structure a multi-step pipeline
Use [multi-step.yaml](examples/multi-step.yaml) with [check-file.sh](examples/check-file.sh)
and [report.sh](examples/report.sh) in `docs/examples/`. Source arrives read-only. Commit scripts
as executable (Git mode 100755). The image needs `sh` and `wc`. Literal `withItems` runs the check
twice, passing each item as an argument via `inputs.parameters`. `onExit` reports final status.
Put anchors like `&source` inside valid fields. Extra top-level keys fail. Define each key once.
A YAML merge key `<<` can only add fields. `templateDefaults` shares the image and directory.
Merge `env` by name and `volumeMounts` by path. Default `retryStrategy` reaches `steps` and `dag`.
Manifest parameters require base64, as in `{{=sprig.b64enc(inputs.parameters['data'])}}`.
## Share a template
An administrator installs the `WorkflowTemplate` in the pipeline namespace. Oberth only reads it.
Use literal names in `templateRef: {name: checks, template: lint}`. On "shared template is missing",
check the name and namespace. Keep steps that need grants in the repository workflow.
Inherited `spec.templateDefaults.activeDeadlineSeconds` limits Pods. Keep explicit deadlines,
`timeout` and source paths on leaves. Resource templates refuse source. For unscheduled workflows
without resource templates, you can put the source plugin alone in defaults. On each leaf set
`inputs.artifacts` to `[{name: source, path: /work/src, mode: 0755}]`. If decoding drops list
entries, repeat the missing inherited entries, including mount paths.
## Source is explicit and private to each step
For an input artifact, use plugin `oberth`, key `{{workflow.parameters.oberth-source}}`,
configuration `{"version":1,"kind":"main"}`, path `/work/src`, mode `0755`. `oberth-*` is reserved.
`/work/src` needs this input or a volume. Pods get the admitted commit. Writes stay local.
Symbolic links and submodule entries are not delivered. For main source only, Oberth adds
`safe.directory=/work/src` to Git settings. Pins (`pin`, full repo and commit on its default
history) go to `/work/sources/<name>` without `.git`. Admins grant each pair, even within a repo.
`oberth access allow --kind source-pin <consumer> <producer>`. Refusals name the pair.
Scratch files disappear. Log until eviction or purge, pass `outputs.parameters` or upload with a
granted secret. Oberth has no artifact repository. `validate` warns about missing destinations.
For public text in a secret-free workflow, declare output parameter `journey` with `valueFrom.path`
and set `oberth.ci/report: journey` in leaf `metadata.annotations`. Read `steps[].report.value` in
`run_get` view `full` for the run's lifetime. The latest attempt gets 64 KiB per step, 256 KiB per
run in plan order. Excess returns a reason. Use base64 for exact bytes. Treat reports as untrusted.
## Pass refs as data
Every run has `oberth-trigger` and `oberth-schedule`. Pass them via env or arguments and quote
shell variables. Only schedules fill the entry name and supply `oberth-ref` and `oberth-sha`.
The entry is empty otherwise. Triggers cannot override parameters. Commit defaults or split files.
## Ordering, retries and deadlines
Use Argo steps, DAG dependencies and retries. Semaphores are refused. For holds, omit the step
`activeDeadlineSeconds` or use literal seconds. A parameterized limit disables holds on that step.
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
Existing claims need an admin grant. Copy the refusal's command, for example
`oberth access allow --kind pvc --tier ci 'forge/team/app' 'build-cache'`.
Mount caches away from source and point tools there; branch code can poison them. Use separate
release claims, `volumeClaimTemplates` for per-run storage, and dependencies to order writers.
Patch-only holds retain writable shared-cache claims until Pod exit. With ReadWriteOnce storage,
other runs' Pods on other nodes can wait throughout the hold; release it or use per-run claims.
Check each step's requests, selectors and affinity. For "no node fits workspace steps", compare
the named node, request and allocatable. Reduce requests or find a fitting node. Bound volumes
mounted together must fit a common node. "bound volumes have no fitting node" names the claims,
volumes and nodes to rebind. When all bound volumes fit together, even unmounted Pods follow them.
Unpinned claims and per-run templates allow different nodes. If local per-run claims split a run,
the first unschedulable report fails it with "volumes bound to different nodes" and the names.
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

Lost reply? Check [grants](operations.md#grants-and-secrets) and stored state before retrying.
Store rules let the server write values. Steps can read only their own prefixes.
## Kubernetes resources and virtual machines
Resources beyond CPU, memory, ephemeral storage and huge pages (e.g. `devices.kubevirt.io/kvm`)
need exact `--kind device` grants per step. Resource templates need a capability. Copy
[resource.yaml](examples/resource.yaml) to `.oberth/build.yaml`. Save
[resource-capability.json](examples/resource-capability.json) for the administrator. It permits
`resource-writer` to create ConfigMaps in `build-resources`. First create the target namespace,
pipeline executor account and RBAC. As Oberth administrator run
```sh
oberth workflow capability grant --repo <repo> \
  --capability "$(cat resource-capability.json)" --reason 'Create build notes'
oberth workflow capability get <repo> --json
```
Oberth sets `serviceAccountName`. Remove the generated `build-note-` ConfigMap after the example.
A capability over a Pod-creating kind (Pod, Job, virtual machine) runs any Pod in that namespace,
bounded only by its Pod Security and the account's RBAC.
Oberth namespaces are excluded. Never bypass refusals with branch infrastructure keys.
## VM network and cleanup
For VM Pods request `--egress-allow '[{"namespace":"oberth-walk","port":22,"protocol":"TCP"}]'`.
All runs share access to those Pods, subject to ingress rules. Retain other needed entries.
Owner references cannot cross namespaces. Use exit handlers. A repeated branch cancel skips them,
as does the first tag or promotion cancel. `--force` confirms. Read the workflow and namespace
in the termination warning. The walk names its VMI, Job and claim after the workflow. Inspect with
`kubectl -n oberth-walk get vmi,job,pvc`. Check UIDs. Use `kubectl -n oberth-walk delete vmi NAME`
for the exact workflow name, then repeat for its Job and PVC if present.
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
Default-branch pushes and schedules using `build.yaml` open CI issues on failure. A newer pass,
passing promotion or delivered fast-forward closes them. Assisted, cancelled, restart-cut and
evicted runs are no evidence. Never change stored run state. Owners close manual issues.
