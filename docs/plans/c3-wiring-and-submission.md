# C3: Wiring and submission

## Purpose

C3 turns an exact ref update or manual request into one sealed admission, then
keeps its source and starts one Workflow. It also resolves canonical upstreams,
checks repository connections and manages explicitly confirmed host trust.
C2 decides authority before sealing and records accepted work; C4 admits YAML; C5 executes and
observes; C6 owns Git and source; C11 owns health, readiness and metrics.

## Owned data and public contract

C3 owns `internal/app`, its consumer ports and their fake/contract suites.
The [shared Go declarations](README.md#shared-contracts) define shared values.
C3 keeps only a receive-lifetime admission stash and connection probe results
in memory. C7 owns every durable run, receipt, admission and native identity.

### One prepared admission

C3 calls C4 Prepare directly once per admission with Policy and handles
AdmissionError directly.
C3 is the only caller of Prepare outside admission; there is no outside adapter
or injected Preparer. Audit, source retention and native Create consume the
same sealed result; recovery adopts owned Workflows or submits a missing one from the stored seal without preparing again.

### Adapter contracts

| Operation | Contract |
| --- | --- |
| **Delta:** `Admit`, `Check`, `Submit` | Select build YAML for branch, promotion, schedule and ordinary tags unless an explicit branch push selects a non-release file; select release YAML or an approved administrator route only from release-tag authority. Read exact commit bytes, with tested commit separate from pushed object. Load current file/tier grants, account and config snapshots. Conditional step credentials need a run ref equal to the server default branch. Ordinary admission proves its commit reachable from the fresh forge head; completed operator default-push delivery proves its exact accepted post-push head extends the fresh forge head, or bootstraps a verified empty forge. Unknown, non-default or unreachable proof withholds only that credential; it never refuses the file. Missing approvals still refuse. Unconditioned grants are unchanged. C4 seals each withheld reason into the grant evidence and step plan for run get, MCP and audit; the store enforces separate account scopes without a broker condition check. A conditioned push is prepared again after local receive completion using the post-push proof bound to its durable receive; forge publication still follows CI. Other pushes call C4 Prepare once. Check uses inspect mode without writes, Keep, credentials or Create. |
| **Delta:** `Gate` | C6 invokes it with all updates and a quarantine-bound source before any ref moves. Collect every independently knowable finding with its ref/file and C4's exact grant command. One bad ref rejects the whole push. Tags always require admission, including uplink pushes without a run option. Parked/deleted updates skip preparation; absent optional build YAML starts nothing; a missing explicit file or release YAML refuses. A push carries at most one release tag: the commit or one tag object on it. Delivering it upstream is the gate's last step: a failed delivery refuses the push, a delivered tag is never refused, also on expiry. The gate has the shared 30-second forge wait plus a fixed ten-second decision and refusal-reporting reserve (40 seconds total); a refusal already there when it expires is returned with its own remedy, and otherwise, an approval racing expiry included, it refuses saying admission did not finish in time. |
| `Deliver`, `Forget` | After refs move, check durable receive deduplication and pass the canonical stateport batch, including branch deletions, to C2 Accept once. Replays share one submission worker. A lost stash permits preparation only before the first durable admission; a refusal then records a failed run with findings. Forget drops the stash when the receive ends. |
| `StartRun`, `Recover`, `Close` | Accept, Keep, Create once, bind name/UID once through C2, then apply durable stop intent. Recovery scans durable unbound admissions once at startup and repeats Keep before binding an owned Workflow. Confirmed absence without a prior create reservation reconstructs the stored seal with matching digests and calls the existing fixed-name Create once. It reads no fresh source or policy. Foreign ownership refuses binding; read errors leave the run unbound. A failed Create consumes one native disposition: a confirmed refusal records workflow creation refused; an unknown outcome keeps its original diagnostic and allows startup to continue. Its immediate read can adopt an owned Workflow but cannot prove refusal. A later startup reads a prior reservation once without a POST: an owned Workflow is adopted; confirmed absence records workflow creation refused with the saved original detail. Read failures and failed refusal writes block startup. No queue, timer or retry loop is added. Close drains accepted submissions before dependencies close. |
| **Delta:** `PendingGrants` | Inspect every configured build/release/routed file at one default-head commit. Return grant findings on demand. Missing optional files skip; unreadable or invalid files return an error and no partial list. Nothing is stored or refreshed. |
| Release facts | C4 calls `PrepareHooks.ReleaseFacts` after authored admission checks. C3 supplies the stable vMAJOR.MINOR.PATCH tag, peeled commit, exact containing default head from C6, and passing latest build result from existing repository run history; a newer rejected branch build blocks release. With no explicit file, a rejected branch push counts as a build failure; no sealed file identifies a routed selection. Build evidence reads at most two pages (400 runs), newest first, indexed by repository and exact commit; older evidence requires a fresh build. Successful and in-flight release runs define the known version floor; no known release means no floor. A new release refuses a version any earlier release run used. Administrator release reruns require fresh forge default-branch ancestry before reusing the loaded original admission and its parameters; they check the current floor and refuse changed release identity, file or assistance. No new store record is needed. |
| Source binding | C4 calls `PrepareHooks.PrepareSources` with all discovered descriptors before `BindSource` binds declarations. C3 starts all distinct allowed pinned (repository, commit) decisions together (at most four, C4's pinned-destination limit), waits for them in parallel under the existing per-read bounds, and keeps each decision only for this admission; another admission through the same submitter decides again. Prepared pins bind without I/O even after cancellation, preserving decided refusals while the admission remains refused. C3 binds explicit canonical consumer/producer policy, default deny (a repository pinning its own older commit is a pair like any other; a refused pair prints the installer command that allows it), registered producer identity and reachability from its refreshed default head: the forge's head decides when it answers: an eligible recent local head that already reaches the pin keeps the three-second head wait, while a pin requiring a live answer gets the shared 30-second forge wait (bounded by admission), and so does the head it last answered to an admission read within 15 minutes, while its ordered generation remains current under C6; a compatible refresh carries the observation forward with its original time; for a forge that is slow or unreachable, the head the cache holds decides a commit it reaches only while the cache was refreshed from that forge (its address, catalogue ID and default branch) within 15 minutes, and any other outcome refuses the pin naming the producer's forge. A pin of the pushed repository's own commit first uses the proposed default head or a cached default head refreshed within the same 15 minutes; otherwise it reads the live forge head under the same 30-second bound, and an unanswered forge cannot authorize it from an expired cache. C4 attaches template/artifact/path coordinates. |
| `TrustHost`, `Repin` | Scan through an injected SSH scanner. Retain only operator-supplied fingerprints or keys explicitly confirmed with `yes`; unattended `--yes` alone refuses and prints offered fingerprints. Re-pin reports old/new fingerprints, replaces only that address and preserves unrelated bytes; ambiguous host patterns refuse. C9/C2 own identity generation, persistence and audit. |
| `Checks`, `Jobs` | Probe through C6's Git RemoteRef(HEAD), so protocol errors are failures. Return each live probe result without caching; a later success has no stale failure. Pass observation, log, cancel and hold values through shared types. |

C10 calls Admit; a manual schedule trigger is an ordinary submission. Native
child discovery, proof and pause synchronization belong to C10/C5/C2. C3 owns
no public route/tool, scratch directory, status model or publication record.

**Delta:** The submission audit `<ci|release>.argo.submit.binding` is attributed to the run
actor and commits with acceptance. Read its repo/upstream, ref, commit/object,
trigger, file, namespace, accounts, automount, credential declarations, sources,
receipt and exact spec digest from the sealed view. Include no secret bytes.

C7 owns the canonical acceptance, stored run and result values in
`internal/stateport`. C2 and C3 use those values directly. C2 `Decide` checks
caller authority, repository state and archive before sealing. Its `Accept`
adds audit and events and makes one store call, without rereading authority,
policy or grants. One batch includes runs, rejected admissions, deletions and
the receipt; deletion cancels active branch runs and records publication intent
in that same transaction. C3 never splits a mixed push into several calls. An explicit file selector stays in request and run attribution even if replay refuses admission. Reruns retain it and repeat current file/route/grant checks; rejected optional workflows supply neither build evidence nor CI issue facts.
C3 implements the service starter port for reruns, promotions and schedule
children; C2 never prepares, creates or recovers a Workflow.

## Allowed dependencies

[dependencies.json](dependencies.json) lists exact imports. C3 uses shared
actor/admission/source/native/step/config values, C4 preparation and native schema
validation, and C2 service seams. Git uses `internal/gitport.Git`. Source,
authority, persistence, native and observation implementations arrive through
consumer interfaces. Preparation is the direct C4 call, without an outside
adapter. C3 imports no concrete cache, store, schedule reconciler,
installer, log store, watch or health adapter. C11 injects every dependency.

## Invariants and budgets

- **Delta:** Require every port, attributable actor, canonical repository, valid trigger,
  run identity and fixed-length Workflow name before effects. C6's reponame
  validates names; C3 has no rival parser.
- **Delta:** One sealed view supplies the audit, source roots and Create spec. Nothing
  after sealing reloads policy, grants, defaults or templates. Keep takes the
  sealed source bindings. C6 derives retained roots from their
  recorded revisions and checkout inventory, including tested commit, pushed
  object, own ref and default head; C3 does not pass a separate revision list.
- Acceptance failure permits neither Keep nor Create. Keep failure prevents
  Create. C5 checks ownership after an uncertain Create. Only a live lookup can
  prove absence. A recorded refusal settles that run and lets startup continue.
- Accepted work runs on server lifetime despite caller cancellation. Push
  feedback waits at most 10 seconds and includes the run/watch link; this does
  not bound accepted submission lifetime. Stop intent survives Create and
  Terminate never downgrades. C11 stops receives and drains Close first.
- Pending declarations are computed without partial success. Source policy is
  at most 64 KiB, 256 consumers and 64 producers per consumer. Each pinned admission
  reads current source-pin access decisions over installer policy; revoked pairs
  override installer pairs across restarts. Main-only admissions add no policy read. C4/C6 own document
  and source bounds. Repository probes have a 15-second deadline.
- Every reason/remedy comes from one catalogue and meets the public 40/80/120
  limits. C3 adds no workload cap, execution queue or submission journal.

Core estimate: 1,350–1,600 Go lines. The first design built came out 1.8 times
its paper estimate; an estimate is a range, and built code is measured.

## Inspections

| Requirement | Inspection |
| --- | --- |
| [REQ-C3-001](REQUIREMENTS.md#req-c3-001) | `TestAtomicDeclarationRefreshContract` (contract_test) |
| [REQ-C3-002](REQUIREMENTS.md#req-c3-002) | `TestReviewedEndpointTrustContract` (contract_test) |
| [REQ-C3-003](REQUIREMENTS.md#req-c3-003) | `TestHonestRepositoryProbesContract` (contract_test) |

`TestPreparedSubmissionUsesSealedSpec` compares sealed audit, source and Create
after changing live defaults/templates. `TestPendingGrantsNeverPartial` checks one head, optional files and failed reads.
`TestGateRefusesWholePushListingEveryFinding` and gate deadline controls check
all-or-nothing admission. `TestDeliverAcceptsOncePerReceive` checks replay;
`TestDeliverAfterCrashRecordsRefusal` checks post-crash findings.
`TestKeepBeforeCreateAndCrashRetry` covers each handoff and owned adoption.
`TestAcceptedPushSurvivesProcessKillBeforeWorkflowCreation` kills the submission
process after push feedback, reopens SQLite, and checks unchanged sealed input
and one native POST across starts. `TestRecoveryCreationFaultsDoNotLoop` checks
creation faults without retries. `TestStopIntentDuringCreate` and
`TestCloseDrainsInFlightSubmission` check stop ordering and shutdown. Trust/probe
contracts include mixed fingerprints, unrelated lines and out-of-order replies.
The push/grant walks prove actual quarantine integration and a repeated push
succeeding after the printed grant command. `TestMessageCatalogue` checks limits.

### Fix and resume

`assist.default_on` defaults true and offers assistance, never a new admission requirement. Admission resolves assist=0/1/unset for every trigger, ref and release classification; only a non-release branch trigger outside the current default ref permits it. An unknown default ref, missing helper/exec transport, invalid hold configuration or a plan with no armed leaves admits an ordinary run with AssistRequested false and no fallback note. An available offer records actual armed capability and its default-offer origin. Both offer types use exact local refs; an unknown local default refuses explicit assist with a sync remedy. Default offers use assist.default_ttl_seconds (1200, bounded by 60 and the explicit TTL), then expire through the native helper and free their run slot. Push acceptance does not inspect or abandon holds. Explicit holds retain their TTL. Only the pusher and admins control default holds or read their live-fix patches. Explicit assist retains its unavailable and protected-ref refusals, including reruns; ordinary policy errors still refuse. `TestDefaultAssistOfferAdmitsOrdinaryRunWhenUnavailable`, `TestExplicitAssistUnavailableKeepsRefusal`, `TestDefaultAssistOfferDoesNotHideOrdinaryAdmissionRefusal`, `TestAssistDefaultResolutionMatrix` and the push/promote/install composition tests guard this separation.

For a terminal failed run, resume prepares the pushed F with inherited assist intent as the current caller, compares C4 execution inputs, plans native retry, accepts an Assisted successor, keeps F and applies the accepted retry. Its existing origin JSON retains the write intent for retry recovery; no Workflow is created. A live hold instead accepts `{id,step,pod_uid,hold_generation}` on the same run: C2 commits audit, cycle and Assisted before C5 dispatches the saved authored command in place. With a live commit argument, the same admission comparison supplies the staged checkout and bounded commit delta. The existing dispatch transaction seals the fix SHA and patch before the helper activates the checkout. The run and native bindings keep their admitted commit. A lost reply is resolved with the exact generation and operation receipt. Restart reconnects observation and never redispatches a held command. A stop cancels the accepted retry; missing, deleting or changed native objects fail it without another retry.

After the last-hold combined patch read and person review, one committed F pushed with
oberth.run=1 enters ordinary full admission. Unused assist availability permits promotion. It inherits no overlay,
cycles or resume origin; C remains the assisted run's tested commit. No observer or patch
read submits work. Only an explicit caller starts RF, whose ordinary exact-commit pass is
the promotion prerequisite. `TestPatchCommitStartsUnassistedEvidence` covers this composition.

Explicit assistance with no armed step prints `assist not used: no steps armed` in push
feedback, including replay. Per-step reasons remain bounded and grouped by reason.
TestReviewEnabledPushExplainsRefusal guards submission and replay.
