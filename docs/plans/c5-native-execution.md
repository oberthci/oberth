# C5: Native execution

## Purpose

C5 supplies C4's native preparation hooks, creates one sealed Workflow, observes
that same object and opens exactly bound container logs and hold operations.
Argo executes the authored graph, retries, locks and TTL deletion. Kubernetes
places Pods and enforces deadlines. C5 owns neither source delivery, durable
history, grants, publication nor a second admission layer.

## Owned data and public contract

C5 owns `internal/argojob`, `internal/argowatch`, native binding values and image
constants. [Shared Go declarations](README.md#shared-contracts) define values;
consumer ports supply native clients, run writes and log capture.

| Operation | Design |
| --- | --- |
| **Delta:** `Hooks` | Transform the admitted native object, verify named account UIDs, append source trust and wrap eligible assist leaves. C4 alone calls Prepare and seals; C5 does not decode or admit authored YAML. |
| `Submit`, `Adopt`, `Cancel` | Post the sealed spec once under C3's fixed-length name, applying an already-saved cancellation as Terminate in that POST. AlreadyExists or an uncertain reply gets one GET and a run/spec-identity check. Adopt reads cache then one live GET on a miss or binding mismatch, verifies original UID/binding and never rebuilds. Only live reads establish foreign ownership or absence. Leave completed Workflows unchanged. First branch cancellation reads live native nodes: Terminate unstarted work, Stop started work; offloaded progress stays Stop. Patch shutdown with a test of exact UID/current mode; Stop never replaces Terminate. No Workflow Delete. |
| **Delta:** `Project`, observation | Map native node boundary paths onto the immutable plan, stripping Workflow prefix and retry-child suffixes. Latest attempt decides; retain attempts and native Pod/container identities. Use stored plan order, with numeric loop indexes; never recompute it on observation. New plans order leaves by global start level across nested DAG and steps calls and group concurrent leaves across nesting, excluding serial calls and hooks. Dynamic entries expand in place; terminal remainder becomes unknown. Persist each failed step's reason and failure class so earlier failures survive shutdown and restart. Only native shutdown evidence or a previously active node permits a stopped diagnosis; Stop preserves exit-handler diagnoses. Shutdown messages written before Pod creation also identify stopped steps without a previous observation. Decode compressed nodes with Argo's packer; offloaded/missing nodes mean incomplete evidence. |
| Watch | Three shared read-only informers: Workflows, Pods and projected Node UID/name/conditions/taints. Strip managed fields and Node heartbeats; retain 10-minute resync and source health. Node changes follow reverse assigned-Pod links. Client-go workqueue handles existing observation keys and I/O errors. Sync before recovery and child discovery. Cache membership grants no authority. |
| Logs | Verify Pod controller UID and node identity before and after opening pods/log. Select a failed init when main never started. Retire live-follow availability for missing sources and retired observers. Archive each finished container within a bounded 30-second attempt; retry only unpublished copies. C8 stores bytes and verifies durable receipts before collection. |
| Holds | List, inspect with arbitrary commands, and release an exactly bound held container. Commands use the step identity and mounts and may change files and downstream outputs; the tool help says so. There is no continue or file tool. C5 owns the paired helper and adds no public endpoint or event cursor. |

Every Workflow C5 submits carries `workflows.argoproj.io/controller-instanceid`
with C9's installation instance ID. Authored metadata cannot select another
controller.

### Executor identity

Ordinary step code can read the executor's Pod token, including through an
output symlink or a parameter-substituted output path. The token fetches its
own run's admitted source. Oberth grants it task-result create/patch in the
pipeline namespace: its own Pod's result or unread results under dash-prefixes
of that Pod's name, as specified below. It reaches no other run's result or source.

A resource step's Pod token belongs to its resource account and also grants
that account's approved resource operations in the capability namespace.
Admission permits no authored container, input artifact or helper in a resource
step, so authored code cannot read that token through these output routes.

Argo mounts `exec-sa-token` in its executor and source-plugin containers; the
authored main container receives no token mount and ambient Pod automount is
false. These mount choices do not keep the executor token secret from the step.
The preparation hook uses the pipeline account as executor account and replaces
that volume source with a projected Pod-bound 3600-second token, root CA and
namespace. Identity evidence records the pipeline account and optional resource
account. Preparation verifies these accounts without a separate executor account.

C5 owns and tests the task-result Role, pipeline-account group binding and one
small cluster admission policy; C9 renders them. The Role permits only task-result
create/patch. For calling Pod name `P` and its last dash segment `H`, a result
with Workflow label `W` must have name `P` when `W == P`; otherwise `P` must
start with `W-` and the result must have name `W-H`. The policy checks both new
and stored results on patch and requires the pipeline namespace and one
non-empty Pod-name authentication extra. Missing optional fields refuse.
This permits unread results for other dash-prefixes of `P`. Generated run and
scheduled-child Workflow names are prefix-free at dash boundaries, so these
aliases name no other Workflow and nothing reads them. The policy matches task
results only, never Pods or controller deletes.
Secret-store login pins its granted audience. Identity projections require a
non-empty audience and its exact grant. Granting the API server's own audience
is an administrator's decision like any other identity grant.

### Release authority

**Delta:** Admission chooses a release step's deterministic account once from
verified release-kind evidence and the operator's exact repository, workflow-file
and step grants, then seals that choice. Native execution uses the sealed
account without choosing again. There is no configured release-role mapping.
Branch CI and ordinary tags receive no release credentials. An identity
projection still requires its independent exact-audience grant.

**Delta:** Configured release identities have no tool, command, configuration,
stored row or audit action. Remove the `release_wif_*` tools and arguments,
`release-wif` command tree and its flags, `argo.releaseWIF` configuration and
generated objects, `release_wif_overrides` records and the repository-wide
account selector; nothing is migrated or aliased.

### Accounts and holds

Each leaf uses C4's sealed selection and identityname for its tier. An ordinary
leaf without selected store grants or conditioned identities uses the pipeline account; a granted leaf
uses its selected step account. Conditioned CI credentials use a distinct default-only step account with a separate hash domain; ordinary sibling values are written to both CI account scopes, while conditioned values exist only in the default-only scope. A resource leaf uses its capability account.
Native execution never selects grants again. CI never selects a release
identity; missing CI accounts refuse without fallback.

**Delta:** Assist uses the single [release gate](#assist-enablement). Eligible
failed containers on their current attempt offer list, exec and release, with no continue
or file tool. An audited inspection dispatch, an armed run without proven physical Pod continuity for every node that ran, or an armed step whose final result is neither success nor a positive never-run skip excludes
the run from CI, promotion and publication evidence. Commands use the step
identity and mounts, may change files and
outputs collected downstream, and the help says so. The native result is
authoritative; the original command code is best-effort diagnostic text.
Eligibility excludes declared and resolved secret routes; it does not certify
image contents, fetched values or readable shared and previously written state. Cycle outcomes are retained as metadata. Release closes the selected generation under the helper close/start mutex, prevents queued reruns and kills and reaps an active authored process group before replying with the release identity. A queued or active operation records abandoned; late completion cannot replace it or rehold. The original failing exit remains the native exit on abandon. Eligible container/script root entrypoints keep their empty logical path and are resumable. One hash snapshot at each hold entry records size, SHA-256 and executable bit; symlink stamps hash their target without following it. Snapshot time consumes the original absolute hold expiry. Source holds serialize inspections and refuse patch reads while one runs. In a local macOS reconstruction of the Oberth source export at `78da320d7` (2026-12-20), the 72-file `.git` held 22,142,599 bytes. The helper wrote a 22,216,704-byte checkpoint per exec. Across five trials, archiving took 12.3–16.3 ms and archiving plus stamping took 24.6–27.2 ms. Exec completion stops its own process group; if Git metadata changed, it also stops processes started by that inspection before restoring the checkpoint and replies with a refusal. Explicit resume stops registered inspections, restores outstanding inspection Git checkpoints, collects only changed source paths and seals the server fold before rerun; refusal keeps the hold inspectable. The helper never invokes Git. C6 supplies C ignore rules, the ignore-matching tracked paths and the delivered manifest in `/oberth-hold/state/assist-manifest.json`, outside `/work/src`; declared output parameters are excluded and unresolved output paths refuse capture. The source plugin shares the helper's private state mount; extracted source contains no manifest file. Failed authored commands enter a new snapshot at their next hold, with the original expiry. `TestAssistPatchAcrossPrivateSteps`, `TestAssistPatchPreHoldWritesExcluded`, `TestAssistPatchConcurrentConflictHeld`, `TestAssistPatchBoundsAndBinary`, `TestAssistOverlayRestartInTransit`, `TestAssistOverlayRehydrateHeldPod`, `TestAssistPatchAppliesAtC` and `TestAssistSiblingReleaseOrderFolds` decide capture and delivery. Assist is enabled for eligible branch runs by default. Before authored code starts, the owner binds the Linux abstract Unix socket `@oberth-hold-<podUID>` and disables dumpability with `PR_SET_DUMPABLE`; either failure refuses arming and asks the user to abandon the hold. The owner gets the Pod UID from downward API env; exec clients derive the name from the server-provided `--pod-uid`, and readiness probes use downward API env. The socket never uses the writable state directory. `TestHoldSocketRejectsWritableReplacement`, `TestHoldAbstractSocketNameTaken`, `TestHoldOwnerNotDumpable` and `TestHoldAbstractSocketRealOwner` decide endpoint ownership. Added `SYS_PTRACE` or `ALL` capabilities in any step container refuse hold eligibility, ignoring case and a `CAP_` prefix. `TestHoldRefusesTracingCapabilitiesAcrossPod` decides this boundary.

C4 computes eligibility over authored effective templates before the assist
transform and freezes it in the sealed plan. Unknown decisions are ineligible;
Assist applies only to steps the plan lists one to one: leaves beneath groups
with a retry policy that can replay work and loop expansions stay unarmed, and every resolved use of a template,
including uses hidden beneath dynamic or bounded subtree placeholders, must be
represented by an eligible plan entry before that template is wrapped. The
[retry rules](#native-retries-and-holds) describe which leaves and groups can
use retries with holds.
C5 records actual arming
on the sealed plan entries. Authored helper paths or environment names remain
admissible as on main and make the colliding step ineligible. Inline steps and DAG
tasks use the same graph node keys; native lookup follows their boundary and
invocation because inline nodes have no template name. Any input artifact
except the product source input, any output artifact or any archive location
makes a leaf ineligible.

C5 wraps the failed container's command with its paired helper, preserving argv,
streams, authored retries and deadlines. It adds no Pod deadline. Workflow and effective template activeDeadlineSeconds/timeout allow arming (`TestHoldArmingPreservesNativeDeadlines`). At hold/resume time, the earliest native deadline caps listed remaining time; expiry refuses, and less than one second plus the observed command duration refuses with `native deadline too soon`, with detail naming Workflow spec.activeDeadlineSeconds and template activeDeadlineSeconds/timeout to increase before a new run. Defaults are merged only into an eligible template about to be armed; unarmed Workflows keep main's sealed shape. Workflow secret/token/CSI admission is unchanged. The helper owns a monotonic TTL (default 20 minutes, maximum
4 hours), paused only for retryable server waits until four hours from the first failure. The notice window starts at the helper's first server offer, not command failure; failure and first-offered times remain distinct in hold lists and durable receipts (`TestHoldOutageLongerThanNoticeWindow`, `TestRecoveredObserverOffersNoticeOnceAcrossRestart`). Repeated observations, waits and reruns never reset the notice or cap; native deadlines keep counting. Helper status owns the live countdown; a renewed helper window replaces an older notice budget, subject to the native cap. Pause, pickup and unpause changes also reach the step log. Hold list and run get use current run state, including terminal transitions. Cooperative release or expiry kills registered inspection process
groups and returns the saved nonzero code. It publishes the stopped signal before killing groups; racing inspections answer closed, not a fabricated child exit. A release reply is written before owner exit. TTL bounds only a functioning
helper's wait; collection, native observation and finalization have no bound
from it. Native lifecycle reasons and exits may differ from the original code,
whose diagnostic text goes only to stderr and may be absent or lost. No closed hold outcome is stored.

Discovery lists every verified armed held row and retains unknown availability. Each row reports actionability and a reason of at most 40 characters; verified holds remain selectable for abandon even when exec or resume is ineligible. Live holds allow future OnWorkflowCompletion workspace cleanup and missing exit metadata. A configured OffloadedNodes reader hydrates the exact Workflow UID/version before hold checks; absent or failed reads refuse explicitly. Wait-until-held uses the listed actionability and the same snapshot as its summary.
Exec and live resume share live Pod, node, plan, deadline and receipt checks; only Running native nodes with a known current helper generation are actionable. Once a Workflow's onExit node exists, both refuse (`TestHoldActionsRefuseWorkflowExitHandler`). Transient refusals ask for a fresh listing and generation; permanent refusals ask to abandon.
Infrastructure and context errors remain errors, so waits cannot infer completion from an unreadable list. Actions recheck and pass the Pod UID and generation to the helper. Start and registration share its
close mutex. An uncertain exec reply is never replayed. The immutable `run.held`
notice is best effort and cannot block native finalization. Asking for assist
alone leaves a run ordinary evidence. An admitted inspection exec sets the
monotonic `Assisted` mark after native preflight and before dispatch, even if dispatch fails. A refused preflight writes no inspection audit or mark. At finish, the
verdict transaction excludes an armed run from evidence if any executed node lacks proven physical Pod continuity. Every attempt of a sealed armed step must succeed, positively skip without running, or fail with positive proof that the wrapper could only pass the failure back to Argo. That proof requires the bound Pod's resolved hold declaration to agree with the native retry ordinal and the sealed wrapper's final-attempt gate. A zero restart counter and a late first cache observation prove no original Pod identity. C5 reuses the complete existing server source-delivery history: a mandatory source consumer must have exactly one bound physical UID, matching the current owned Pod, with successful delivery and no uncertainty or restart. That history retains a first execution even when native observation missed it. No source receipt, an unreadable history, a source-free execution, a missing current Pod or any replacement fails closed. Retained UID changes cannot be cleared. TestFinalRetryNative checks clean retry evidence and excludes earlier failures that may have held or lack proven Pod continuity. TestArmedEarlierAttemptCannotBecomeEvidence and TestMovingStateContract/inspection_evidence guard all-attempt exclusion. Continuity is derived after all retained native nodes are merged, then recomputed for the entire frozen node set from current receipts at finish. Every previous positive bit is cleared before checking current native status, path and owned Pod identity. Absent or offloaded nodes and missing Pods remain unproven. A delivery retry keeps the frozen native verdict without another native read; a frozen observation supplies no current native inputs and cannot reuse positive continuity. No new pre-execution check, UID journal or execution record is added. Only native Skipped type and Skipped phase with no cached or retained Pod or exit qualify without continuity proof: the step did not run (false when or empty expansion; loops cannot be armed). A Workflow retried or resubmitted natively by someone with direct Workflow authority is outside the boundary; the product retries only through explicit fix and resume after an Assisted insert, and a source guard allows that single retry call while rejecting resubmission. Exclusion uses the existing Assisted mark and not-evidence reason for CI, promotion and publication; the operator starts a normal fresh unassisted run. Entirely unarmed runs keep ordinary evidence eligibility. C5 saves frozen final native nodes before
terminal delivery for armed runs, including a first terminal observation; retry
delivery needs no new native read. Evidence completion stays independent of
terminal acknowledgement. List and release do not themselves set it. `AssistRequested` remains resolved display and arming intent. Default offers skip arming when the helper/TTL or native exec transport is unavailable; explicit requests retain their existing refusal. Only successful wrapping records HoldArmed. C3 records ordinary fallback without a note. Default offers use local exact-ref metadata, expire after assist.default_ttl_seconds (1200 by default, 60 through assist.ttl_seconds), occupy a run slot until native expiry or completion, and remain independent of later pushes. Explicit opt-in uses local metadata and the existing TTL; unknown local default refuses with a sync remedy. Only the pusher and admins control default-offer holds or read their live-fix patches; explicit holds retain existing authority. Push feedback groups refusals by reason across the receive, shows at most four reasons and one and-N-more summary, and keeps each line within 80 characters. It uses an authored name only when the complete name and reason fit; otherwise it keeps the complete reason.

### Assist enablement

`admissioncontract.AssistEnabled = true` enables this release. Admission, resume and installer
RBAC use that one gate; no operator setting or environment switch overrides it. Eligible branch runs use the installation default;
-o oberth.assist=0 opts out per push. The lifecycle rules and qualification duties below remain;
unit and Linux race tests do not establish an unrecorded real-cluster result.

| State | Condition |
| --- | --- |
| Active | The structural never-run skip is ordinary evidence in this native lifecycle; wording does not decide eligibility. |
| Active | A restart recorded on an armed step's native node excludes the run, even after success; the retained fact cannot be cleared. Entirely unarmed runs keep native recovery. |
| Active; review required | Fail closed on missing Pod continuity or replacement across every executed node in an armed run. Both captured zero-counter sequences require exclusion, including an unobserved first Pod. Complete existing mandatory source-delivery receipts prove the first physical identity; source-free or otherwise unproven execution is excluded. No pre-execution check or second execution record is added. `TestUnrecordedPodReplacementExcludesArmedRun`, `TestObservedPodReplacementExcludesArmedRun`, `TestPodContinuityThroughNativeFinish` and `TestReviewRetainedProofThroughRealFinish` decide this ruling; `TestReviewCurrentReceiptsAtFinish` and `TestReviewFrozenFinishDoesNotReuseProof` cover final-read and delivery-retry changes; both reviewers still review its implementation. |
| Open | Revisit the direct-Workflow-authority retry/resubmission ruling with both reviewers. It remains outside the product boundary; the product's source guard is not proof that an administrator cannot retry a Workflow. |
| Active | After any inspected chain or held-step rerun, remaining entries, hooks and onExit with a frozen SecretRoute run as in any run only when the repairing identity may push to the run's ref, the same check a push to that ref meets. Otherwise inspection and resume refuse, naming the ref. Only a runtime-injected server exec may request rerun: SO_PEERCRED identifies the caller and its kernel procfs record must show parent PID zero inside the container namespace; helper and inspection descendants refuse without closing the hold. Protocol 3 reruns the saved authored command in place at C with current edits; failed reruns rehold at the next generation under the original absolute expiry. Read the combined patch at the last hold before final resume; its final digest confirms the copy for person review and one fresh-run commit. |
| Open | Both reviewers review the enablement change itself, including repeated held-step fixes and the combined-patch boundary; agent-made untracked state and processes reach a secret step only for an identity that may push to the run's ref. |
| Open | Complete the cluster walk with the paired helper and real source: command fidelity, endings, identity, discovery, restart, secret routes and composition. Measure helper exit, native collection and finalization separately; helper TTL does not bound finalization. |

## Allowed dependencies

[dependencies.json](dependencies.json) gives exact imports. C5 uses shared
admission/identity/native/source/step/config values, native clients, its watch and
C8 log capture. Only C4 native-schema validation is callable; no Prepare,
source runtime, concrete Store, service, transport or installer imports.
`internal/argowatch` has no application imports. C11 injects implementations.

## Invariants and budgets

1. Audit, retained roots and Create use one sealed admission. C5 returns native
   name/UID for a write-once C2/C7 binding at acknowledgement or adoption. Until
   binding, source Load returns retryable 503. Recovery never posts replacement work.
2. Argo Succeeded preserves declared continueOn failures. After durable cancellation or native Shutdown, a non-tolerated failed or cancelled logical step makes it cancelled; without cancellation, zero passed steps plus a non-tolerated failure cannot pass. Under native shutdown its root must also have succeeded to pass. Other shutdown verdicts are cancelled, except a stop that ended a held run (#2618): it fails with the hold end's words. A single listener decision covers all actionable held Pods discovered together. A go-on release removes only its own pause. Killed steps keep native exits as evidence, not author failures. Missing exit
   evidence is unknown. Run failure is infrastructure only if every failed step
   has typed infrastructure evidence. No message parsing or reboot inference
   grants retry authority; retry hints are advice only. Cancelled runs have no run-level failure or retry hint; step diagnoses remain evidence.
3. **Delta:** Preserve authored commands, resources, placement, locks, retries and deadlines.
   Argo's `failedPodRestart` is on with `maxRestarts: 1`. Oberth adds no
   automatic infrastructure retry or run cap.
4. **Delta:** Append `safe.directory=/work/src` once at the next GIT_CONFIG index for main
   source consumers, preserving authored values; pins receive none. Use declared
   Oberth image commands without registry metadata lookup.
5. Observation reads informer caches; a miss or binding mismatch gets one live GET. API errors do not
   establish absence. Stop/Terminate keeps observation through exit handlers and
   holds. Native TTL defaults to one day. The run-record finalizer retains a
   held record's missing terminal evidence until it is recorded before the
   archive-generation handoff. One collection deadline covers evidence, log
   receipts and the handoff: the existing one-day native retention bound from
   held Workflow Finish, or from the first collection attempt for unheld history
   or when Finish is unavailable. The first-attempt deadline is retained in
   Workflow metadata before archive work, so missing run storage, retry, watch
   events and restart cannot extend it. Expired historical collection stays
   closed on replay without rewriting run facts.
   Live observation's one-minute grace only transfers ownership to collection;
   it does not invalidate evidence. Only collection's final give-up invalidates
   completion with AdvanceNative, counts incomplete evidence and emits one
   `terminal evidence incomplete` ERROR after native release or absence is
   confirmed. Failed native cleanup retains collection ownership and uses the
   existing collector backoff solely to reconcile release. A committed handoff
   takes the successful release path even after expiry; an unreadable
   handoff does not authorize evidence invalidation. Missing records or store
   configuration cannot retain the finalizer indefinitely: a metadata-only native update
   records the bounded incomplete reason and removes only Oberth's finalizer.
   An already absent Workflow is settled. No missing record is recreated.
   Terminal nodes without a Pod get a durable never-ran or Pod-missing receipt
   after a live absence check; captured partial receipts remain readable and
   collectible. After archive handoff, the existing collector lists owned Pods
   in pages of eight and deletes them with UID/resourceVersion preconditions
   before releasing the record finalizer. Workflow TTL retains the resume window
   independently. Unfinished Pods are reread live; every readable container source,
   including a waiting container's last terminated instance, needs a durable bounded
   snapshot before deletion with the same preconditions. Capture and deletion share
   source selection. A captured main receipt cannot hide another container after
   restart or replace a live source lookup when the Pod cache is empty.
   Per-run tracking retains source lookup results across bounded collection passes;
   changed informer resource versions replace retained snapshots. An unchanged cache
   view cannot undo a live refresh or absence check; a fresh tracker repeats discovery.
   Before handoff, the same paged owned-Pod listing discovers readable sources missing
   from status.nodes. Their bounded snapshots use exact Workflow/Pod/container ownership
   without inferring an authored step or main role. Missing node identity or archive
   proof keeps the source and archive guard; cleanup rechecks unrecorded-source receipts.
   Later collection passes repeat that inventory and offer missing receipts to the
   existing bounded capture worker, so a Pod becoming readable during handoff can settle.
   At expiry, the collection owner attempts missing diagnostic snapshots directly
   within one capture budget, then commits the updated log-generation handoff before
   deletion. A failed final attempt releases the record finalizer as incomplete;
   committed or unreadable handoff evidence is preserved, and unproven Pods stay.
   After deletion, unscheduled Pods without container statuses get never-ran;
   unstarted containers get conservative Pod-missing gaps, preserving captured logs;
   a crash before the receipt leaves a conservative Pod-missing receipt. Nodes need
   not be fulfilled once the Workflow is final. Deletion errors retain existing
   collection ownership/backoff; no cleanup worker or scheduling loop is added.
   Collection mutations share the native resume write lock. Native Pod GC skips
   unfulfilled nodes and bypasses archive guards, so authored Pod GC remains fenced,
   with no post-finish restoration. TestFinishedWorkflowCollectsPendingPodsBeforeWorkflowTTL
   covers all final phases, an unfulfilled Pending node and an unrecorded owned Pod. Finished-Workflow collection has its own observation worker,
   retry queue, one copy worker and shared API client budget of five requests per
   second with burst one. It admits at most eight Workflow attempts per 15-second
   pass and eight live Pod lookups per attempt, at five collection reads per
   second with burst one. Collection cannot occupy the live observation loop or
   its two capture workers; live observation keeps its existing client budget.
   The existing transient attempt bound precedes archive backoff. Captured node
   receipts skip live GETs and an attempt reuses its first Pod lookup. Deferred
   work backs off from one minute to one hour, capped by that one collection
   deadline, with `run evidence archive deferred` and its retry delay. After the
   deadline there is no further archive retry beyond that final snapshot attempt.
   Replay cannot take ownership
   while the live observer still tracks the run. Historical unheld collection
   only archives logs and patches retention; it never reprojects steps or
   rewrites captured log attribution. Completed run evidence is not rewritten when
   later diagnostic captures reopen the log archive generation.
   Shutdown leaves Workflows intact. Ordered native observations capture source epochs, closures and tombstones before cache delivery. Closed watches force synchronized relists before source recovery. Unmatched owned Pod milestones share the receipt key/byte budget until an admitted Workflow path resolves; overflow and unresolved expiry record omissions. Bounded timing receipts distinguish Pending observation, Pod creation/scheduling, controller times and container lifetime; command endpoints require a verified wrapper receipt. Receipt transactions run outside callbacks, at most once per second while changing, with terminal/hold fences and the existing collection handoff.
6. Reasons are closed phrases of at most 40 characters. Raw native text stays in internal evidence;
   C2 rebuilds public Detail from typed facts and authorized references. Inspection commands retain their deadline and output
   limit. C4 owns spec/plan bounds. A confirmed authored exit keeps its reason and log source through stale startup snapshots; a generic startup diagnosis yields to later exit evidence for the same attempt, including when the terminal node arrives before the Pod exit snapshot. A held command whose wrapper receipt records its own exit N (not 137) keeps `exited with code N` when the container later ends OOMKilled at hold end; the kill stays failure evidence (`TestHoldEndOOMKeepsTheCommandExit`, `TestHoldEndOOMKeepsCommandExitInReads`).

| Typed evidence | Reason | Failure class |
| --- | --- | --- |
| no node / Pending | `waiting to start` | — |
| Pending for the run cap | `waiting for a run slot` | — |
| Unschedulable / synchronization wait | `waiting for a node` / `waiting for sync limit K`, `waiting for mutex N` (N is the lock part after the repository segments; `waiting for a lock` when the name is not plain or does not fit) | — |
| Unschedulable bound volumes have no common node | `volumes bound to different nodes` | infrastructure |
| Unschedulable bound volumes pin the Pod above every common node's allocatable | `<node>: <resource> a>b allocatable`; bounded fallback `volume node <resource> too small` or `volume node too small` | infrastructure |
| Unschedulable workspace volume pinned at exact allocatable request | `<node>: <resource> a=b allocatable`; bounded fallback `volume node <resource> at capacity` or `volume pinned at node capacity` | — |
| Unschedulable workspace volume pinned below allocatable request | `<node>: <resource> a<b allocatable`; bounded fallback `volume node <resource> busy` or `volume node busy`; a CPU or memory pin keeps the resource wait's read-time age and its advisory after 30 minutes (`TestBusyVolumeWaitSurvivesRunningProgressAndPublicReads`) | — |
| Node-specific Insufficient resource on an uncordoned volume node, with no Oberth Pod that may free room | `volume node <resource> unavailable` (bounded fallback `volume node unavailable`); detail names node, request, allocatable and says other workloads hold the rest | infrastructure |
| image pull errors / native quota refusal | `image pull failed` / `waiting for quota`, `quota exceeded` | unknown / infrastructure |
| ContainerCreating / PodInitializing | `starting containers` | — |
| main exit N / OOMKilled | `exited with code N` / `out of memory` | author |
| Native deadline before any container start, last PodScheduled Unschedulable, unassigned Pending Pod or same-attempt retained fact | `step timed out` / `Timed out waiting for CPU`, `Timed out waiting for memory`, `Timed out waiting for a node` | deadline |
| failed source init / authored init without a server receipt | `source delivery failed` (or `failed before starting`) / `init container failed` | author / author |
| NodeShutdown / DisruptionTarget | `node shut down` / `Pod disrupted` | infrastructure |
| affected assigned Pod with positive pressure / otherwise Evicted | `node disk pressure`, `node memory pressure`, `node process pressure` / `Pod evicted` | infrastructure / unknown |
| Stop / Terminate, including exit 143 | `stopped` | cancelled |
| failed/error without exit or Pod | `ended without an exit code` | unknown |
| Skipped / Omitted | `skipped by condition` / `omitted` | — |
| terminal generic start; authored containers never ran | `failed before starting` | infrastructure |
| failed source or secret request with an exact server receipt | `source delivery failed` / `secret delivery failed` | infrastructure |
Run-wide workspace placement intersects the resources of every reachable step,
its effective authored constraints and the existing bindings of every mounted
named PVC. Unbound claims impose no pin. Unreadable or mismatched bindings, and
missing node observations for a known bound volume, remain dependency failures. No fitting node for the bound claims that one step mounts is an admission
refusal naming the claims, PVs and their nodes; steps may use different nodes. The first workspace consumer inherits the same pin,
even when only a later step mounts the pre-bound volume.
If no fitting node holds every bound volume but each step has a fitting node for its own,
only the bound-volume pin is skipped. The run-wide node set still enforces every step's
resource requests and authored placement constraints.
`TestWorkspacePlacementUsesPreboundCache`, `TestWorkspaceBoundVolumeRefusalAtPushBoundary`
and `TestComposedWorkspacePlacementUsesBoundVolumes` guard this admission path.
A verified bound-volume conflict or above-allocatable request fails the step and run
on its first unschedulable observation, with volume names, nodes and capacity facts.
Persist step and node evidence before native termination and terminal reporting.
With a common volume node, requests at or below allocatable wait behind any Oberth
run's Pods. A finished Pod counts if its latest finish/deletion is not before the
pending Pod's Unschedulable LastTransitionTime; missing times also wait. Unassigned
Pending peers not reported Unschedulable may be binding and keep waiting. A peer
with an old Unschedulable condition counts only after its assignment is observed.
Fail immediately only on an uncordoned node with one shortage and all other counted
nodes excluded by volume affinity or `node(s) didn't satisfy plugin(s) [NodeAffinity]`
(placement node names). With no Oberth Pod that may free room, name node, request and
allocatable, and say other workloads hold the rest. Use the existing namespace Pod
watch's node/namespace indexes; add no watch or rights. Ambiguity/unhealthy watch waits.
`TestPinnedVolumeWaitsForUnassignedRunPod`, `TestPinnedVolumeAttributesShortageToVolumeNode`,
`TestPinnedVolumeObserverWaitsForBindingOberthRun` and the peer/cordon tests guard this.
`TestBoundVolumeRefusalRejectsSplitNodes`, `TestBoundVolumeRefusalRejectsAboveAllocatable`,
`TestBoundVolumeRefusalKeepsTemporaryShortage` and
`TestBoundVolumeObserverStopsAndFinishesBeforeNativeDeadline` guard the distinction.
A run is queued until one of its steps has started (a node of it ran or
failed, in any attempt; a skipped step has not) and running from then on,
never queued again; its start is the earliest start of a started step. A
current reason follows the first concrete current step wait in stable plan order,
including while the run is running; otherwise use an applicable Workflow wait or the queued fallback.
An obsolete waiting rank never overrides a newer cause. A verified live hold for a fix takes precedence;
resumed always and assisted-on-pass keep their existing not-evidence reasons. At a changed held-source patch checkpoint, record passed and in-flight main-source steps atomically with the patch seal. The paths survive restart, empty fixes and bounded cycle pages. A recorded pass or a later pass of a recorded in-flight step retains its native verdict with `passed before patch`. A passing repair of that same native step after its own sealed patch in the final chain clears the qualification for that step. A passing run with any remaining qualified step reads `passed before patch; not predictive`. Source-free steps and unchanged patches add no invalidations. `TestHeldPatchInvalidatesEarlierSourcePass`, `TestPassedBeforePatchAppearsOnEveryRunSurface` and the sealed-cycle tests cover projection; checkpoint rollback and backup tests cover durability.
A public projection batch writes at most one run.updated and no control revision;
raw message churn with unchanged public facts writes neither steps nor evidence generations. Failure capture retains the first raw message per source in `NativeDiagnostic.failure_evidence`, capped at 8 KiB per run/step diagnostic; Pod and Workflow events are read by object UID before expiry, and affected node conditions are captured at failure. Admin run detail exposes this evidence; scoped readers receive only allowlisted reason codes, object kinds, UID-bound objects, counts, timestamps and exits after event expiry and database reopen (`TestFailureEvidenceSurvivesEventExpiryAndStoreReopen`); reasons and verdicts stay typed.
A Pending step whose Pod ran, exited, was evicted, disrupted or timed out says `starting containers`
until its node phase advances; waiting for a node and image pull failures keep their waiting reasons.
Step reasons follow the displayed status after evidence merges; newer Pod exits cannot label queued or running steps as passed or failed. Pending scheduling observations retain one Pod creation timestamp and the effective limiting request (including the Argo sidecar, init maxima and overhead), using the single schedulingResource classifier. No container may have started and the Pod must remain unassigned with its last PodScheduled condition Unschedulable. A deleted Pod retains these facts for the same native NodeID, including a deletion observed before the terminal Workflow update. At a native workflow deadline or template timeout the fact supplies the terminal reason and class; the native finish transition freezes the read-time duration. Elapsed seconds are never persisted; absent endpoints remain unknown. Without a live Pod or retained scheduling fact, the native deadline becomes `step timed out`, class deadline, only if HostNodeName is empty and the same attempt was never observed Running or terminal. A collected execution Pod keeps its previous terminal diagnosis, source and identity; a last-seen Running attempt retains the ordinary node failure wording (`TestSchedulingDeadlinePreservesExecutionAfterPodDeletion`, `TestSchedulingDeadlineHostAssignmentWithoutPreviousPod`). The native workflow deadline or template timeout includes Pending time; template activeDeadlineSeconds becomes a kubelet-enforced Pod deadline from Pod StartTime. Oberth adds no execution deadline. `TestSchedulingDeadlineAfterPendingPodDeletion`, `TestSchedulingDeadlineWithoutRetainedSchedulingState`, `TestSchedulingDeadlineResourceDiagnosis`, `TestSchedulingDeadlineRequiresNeverStartedUnschedulablePod` and `TestSchedulingDeadlineRecordedPodEvents` guard this projection.

A server receipt binds run, Workflow UID, node, step path, physical Pod UID and native Pod restart counter. Only the server records its own terminal delivery failures in C8, never a retryable refusal. A later successful delivery of the same kind supersedes the failure, including across restart and reordered writes. The native failure must fall during delivery or within ten seconds after it (native timestamps have whole-second precision); a live source Pod must have a failed source init, confirmed by a fresh owned Pod read when its cached status lags. Database reads recover within the delivery request deadline before a terminal refusal; step text, images, container names and client-supplied records grant nothing. Failed source/secret steps without a receipt stay author when receipt storage is certain. An exact terminal delivery whose receipt write failed changes otherwise author failures to unknown, with no automatic retry. A successful delivery with a lost receipt still supersedes older failures and leaves later command failures author. An unreadable delivery index makes otherwise author failures unknown; independent native infrastructure, cancellation and deadline diagnoses remain. Observation continues and retains the unknown result independently of the run-log write; cancelled and deadline outcomes retain their native class. The never-started fallback requires native waiting states with no prior start or
restart. Image, deadline, node and authored-init diagnoses retain their typed
reason, failure class and retry hint.

A plugin-socket failure caused by a source-template result reference is author
failure. Waiting for a restarting server belongs to the C6 plugin, within the
step deadline; it does not consume the author's native retries.

Core estimate: 2,200–2,650 Go lines. The token swap and token rotation require
real walk proof.

## Inspections

| Requirement | Inspection |
| --- | --- |
| [REQ-C5-002](REQUIREMENTS.md#req-c5-002) | `TestPrivateExecutorAuthorityContract` (contract_test) |
| [REQ-C5-006](REQUIREMENTS.md#req-c5-006) | `TestTruthfulNativeObservationsContract` (contract_test) |
| [REQ-C5-007](REQUIREMENTS.md#req-c5-007) | `TestSeparateCiAndReleaseIdentityContract` (contract_test) |
| [REQ-C5-008](REQUIREMENTS.md#req-c5-008) | `ui` (walk_step) |
| [REQ-C5-009](REQUIREMENTS.md#req-c5-009) | `failing-build` (walk_step) |
| [REQ-C5-010](REQUIREMENTS.md#req-c5-010) | `release` (walk_step) |
| [REQ-C5-011](REQUIREMENTS.md#req-c5-011) | `push` (walk_step) |

`TestProductMountsStayInsideAdmissionRoots` proves every mount native execution adds is under a root in admission's exported `ReservedMountRoots`.

The executor contract applies the hook through Argo's Pod patcher and checks
mounts and projected sources. `internal/argojob/argojobtest` holds the task-result policy and access oracles.
`TestTaskResultPolicy` compiles CEL and checks own
result, foreign result, missing extras, UPDATE relabeling, plain Pod UPDATE
without subResource and unmatched DELETE. `TestWorkflowNamesPrefixFree` checks
run and scheduled-child names. Submit/adopt/cancel tests prove one POST, ownership,
absence and monotonic shutdown. Projection tests cover retry folding, order,
dynamic remainder, typed failure classes, missing evidence and short reasons.
`TestBInspectionSurface` permits arbitrary executables, redirection and file changes;
`TestBInspectionSurfaceContract` checks the tool help and removed tools.
`TestBOriginalDiagnosticIsNotNativeExit` keeps native results authoritative when
the original diagnostic is present or absent. `TestBAllResolvedSecretRoutes`
checks declared and resolved secret exclusion without certifying residual state.
`TestBExecAdmissionBarriers` checks start/register against close, and
`TestBImmutableHeldEventRealStore` checks immutable notices against the real store.

The executor authority inspection also uses `TestTaskResultTokenIsConfinedToItsOwnPod`
and `TestTaskResultRoleHasOnlyNativeExecutorPermissions` for API authority, and
C6's `TestExecutorTokenFetchesOnlyItsOwnRunsSource` for source authority. The
mount-shape test alone does not prove either boundary.

The walk plants an output symlink, uses the leaked token against another run's
results and expects refusal; proves Argo accepts the token swap and rereads a
rotated token; checks completed Pod labels and no controller admission refusals;
restarts the server during a multi-step source run; and exercises adoption,
Stop/Terminate and logs. Held-step activation checks are listed only under
[Assist enablement](#assist-enablement).

### Fix and resume

PlanResume validates live binding, released finalizer, Failed/Error phase, unstopped state (a stop that ended a held run, #2618, counts as unstopped), terminal Pods, no deletion/offloaded nodes, one hour of remaining native TTL and sealed spec plus known collection patches and the hold pause's own suspend and stop. Native FormulateRetryWorkflow is called once inside recover with a logger, then compressed and size-checked before effects. Its remaining entries, including workflow hooks and onExit, refuse output parameters until a native walk proves task-result safety. Claims using OnWorkflowCompletion refuse. ApplyResume uses exact UID deletes followed by one UID/resourceVersion-tested patch of status, labels, annotations and finalizers; it also removes the stop that ended a held run. Passed native outputs, artifacts and retained workspace claims remain. R1 is immutable; its carried step logs remain readable from R2. NativeUID resolves every run binding. Recovery owns accepted resumes before ordinary tracking, and never creates a Workflow.

Protocol 3 keeps the same run, native identity and Pod through hold, explicit rerun and hold again at the next generation. The saved authored argv reruns in place with its original directory, environment and streams. A live commit uses a bounded staged main checkout; activation quiesces inspection, checks input artifacts and changes only the private source contents. Frames bind the generation and operation id; status returns recorded results, and repeating an operation never re-executes. The server-origin peer check, exact native binding, close mutex and wrapper-restart refusal remain. Eligibility, consumed-result, frozen remaining-secret-route, held-Pod, durable attempt receipt and native-deadline checks precede acceptance; eligible held siblings are independent. Audit, the S1 cycle and Assisted commit before dispatch. Exec opens or joins that same cycle; a nil BeforeExec refuses before dispatch (`TestHoldExecRefusesWithoutRecordingFence`). A non-server peer cannot rerun (`TestNonServerPeerCannotRerunHeldCommand`). Failure says `fix command failed` and reholds; the idle window spans generations and is never renewed. Accepted reruns finish under native deadlines; failures after idle expiry end assistance. Sibling work uses the hold budget. Temporary server refusals pause the clock within the four-hour cap from the original failure. Expiry says `hold expired`; abandon, expiry and cancel stop inspection groups and never start a rerun. Observation records exact helper results or unknown/lost and closes older generations; generation enters notices and wait dedupe. Restart observes receipts and never redispatches. Resume recovery reads the helper final output from the namespace-scoped WorkflowTaskResult before controller completion, verifying the Workflow owner, physical Pod, generation and operation; native completion remains the fallback. Recovery alternates executor-receipt and helper/native reads at 250 ms intervals. A confirmed held reply returns unknown immediately. A live commit uses the same generation and operation receipt. Terminal-failure `{id,commit}` retry above is retained, including its inspected-chain secret boundary. The single release gate enables this flow for eligible branch runs by default; native qualification retains the duties above.

Collection replay uses the committed archive handoff before recapturing; a failed finalizer patch remains replayable after SQL transfer. An absent Workflow without affirmative handoff remains unsettled. Delivery owners register callbacks before work, drain them and reconcile every missed success/failure before handoff.

The agent fixes in the held step, explicitly reruns and repeats; it reads and preserves the
complete combined patch at the last hold before final resume. Confirm the final patch_digest,
then review with the person and make one commit for a fresh unassisted pushed run. A committed repair uses a parked push and a live resume with its exact head.
Live holds create no successor. Attempt counts include no-exec
resume and unknown dispatch, not successful fixes. Binary files use the same path and size checks.
Never print secrets or the environment during assistance. These instructions do not activate
the gate or waive the existing Pod-replacement/retry-authority reviews and real native walks.

### Native retries and holds

Explicit bash and /usr/bin/env commands use the same hold wrapper, preserving argv and image.
Bounded leaves with Always, OnFailure, OnTransientError or an omitted policy can combine native retries and holds. The helper uses Argo's zero-based retry index and the
authored literal limit, keeping the authored retry strategy and backoff intact. A failure on the
configured final attempt can hold. Earlier command exits go straight to Argo, including
a non-transient failure that Argo ends early under OnTransientError. TestFinalRetryNative
checks a retry that passes and a final failure held on the second Pod.
OnError leaves hold a failed command on its current attempt because Argo does not retry
that command failure. A replayable DAG or steps group stays ineligible for leaf holds,
including OnError groups whose siblings can trigger a replay.
A canonical zero limit or a literal false expression proves no replay for a leaf or group.
Expression-only retry uses Argo's Always default. Replayable leaves with an unresolved
limit, a nonliteral expression or a maximum retry duration stay ineligible. Unknown
policies stay ineligible. TestAssistFailureRetryPoliciesArmFinalAttempt covers bounded
leaf policies. TestAssistErrorRetryAncestorsStayUnarmed covers effective group policies.
TestAssistTransientRetryPoliciesStayUnarmed checks the same gate for transient group retry.
TestErrorRetryWrapperHoldsFirstFailedExit and TestErrorOnlyRetriesDiscoverEveryFailedAttempt
verify immediate hold and native discovery on error-retry attempts.

Original command launch errors also enter the same generation-one hold with exit 127; fixing the executable permits the saved command to rerun. TestAssistCommandLaunchFailureArming and TestHoldOriginalLaunchFailureCanBeFixed cover missing executables, permissions, interpreter errors and repeated failures. Cancellation and owner setup failures still terminate normally.

### Authored-command CPU receipt

The existing assist wrapper reads its own cgroup v2 cpu.stat usage_usec before
and after each run of the authored command, with no collector process, sidecar,
mount, capability or RBAC addition. It exports CPU seconds and command wall
seconds through the existing hold output on success and failure, preserving
them across a later hold result. Missing, unreadable, invalid or v1 counters
produce no sample. Failed command launches still hold for repair and supply no CPU sample.
The receipt adds the original run and every in-place rerun, also one that a
release stopped. If one of them has no sample, the receipt has none. Commands
run during a hold are not counted and the record does not show them. Native
timing accepts only a declared wrapper output matched to its observed Pod UID.
TestCPUWrapperReadsFakeStatAroundCommand, TestCPUWrapperCountsOriginalAndResumedCommands,
TestCPUReceiptCountsReleasedRerun and TestCPUReceiptRequiresWrapperAndPodIdentity guard collection.

### Git inspection checkpoints

If checkpoint creation fails, the inspection never starts and an explicit rerun
can proceed without an inspection checkpoint to restore. If checkout replacement
and rollback both fail, the `.oberth-git-*` stage retains the prior Git tree for
recovery and the helper refuses capture.
