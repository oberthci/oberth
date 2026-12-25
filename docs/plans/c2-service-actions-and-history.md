# C2: Service actions and history

## Purpose

C2 accepts attributed work, checks scope and grants, coordinates publication and
presents run, promotion, publication, issue and event history. Each action checks
authority and inputs, commits its fact with audit and events in one C7 transaction,
then performs at most one external effect. Argo executes; Kubernetes places Pods;
Git fences ref changes. C2 has no execution queue, scheduler or progress merger.

## Owned data and public contract

C2 owns `internal/service`, runtime `internal/clientcert/issuer`, the authority
and message catalogues, and consumer ports. Test authorities live in
`internal/clientcert/issuer/issuertest`; installation owns authority creation. [Shared Go declarations](README.md#shared-contracts)
define values. C7 owns disk state; C11 injects C3/C6/C7/C8/C10 adapters.
C2 keeps per-ref locks, per-run hold slots, scan slots and publication retry timers
in memory, rebuilt from durable facts at startup. One server process is assumed.

| Action | Contract |
| --- | --- |
| **Delta:** Receive / accept | Stable receive ID deduplicates the original actor and exact old/new object outcome. Operator/installer pushes run; agent pushes park unless `oberth.run=1`. Agent pushes to the default branch refuse with a promote remedy. Version tags and administrator release reruns require fresh forge default-branch ancestry and release admission; ordinary tags use CI. Parked is an outcome, never a run status. |
| Run / check / cancel | C3 prepares once in the receive gate. Acceptance stores runs, receipt, seal, audit and events before submission on server lifetime. Check authorizes exact revision/bounded overlays and calls inspect mode without effects. Branch cancel requests Stop, then Terminate on repeat; C5 chooses Terminate when live native nodes show no execution has started, independent of stored progress. Release/tag/promotion use Terminate immediately. The escalation hint appears only when the fresh run read still reports running. A cancelled verdict names the cancelling identity from its durable obligation and gives restart guidance once: a new push or requested rerun, or a new promotion from the original passed run for promotion work. Only admins force release/tag cancellation; non-admin cancel/rerun is limited to in-scope branch pushes. |
| History / logs | Status, wait, lists, detail and logs resolve the same scoped identity and stored plan. Lists use stored counts. Steps remain in their stored plan order, without migration or browser sorting. New plans use earliest leaf start levels across nested templates, stable declaration order within each level, and shared parallel groups across nesting; serial calls and attached hooks do not join groups. Views copy `credential_intent` and `parallel_group` from the stored plan, without exposing a secret name or value. Latest runs are visible; helper containers stay hidden unless requested. The repository list carries, when asked (`recent_runs`), each visible repository's newest 20 runs on any branch or tag oldest first as ID, status, ref and creation time, read in one bounded store query per page under the caller's repository scope; the bar of the latest_run run uses its snapshot. Without the strip, the read takes only each repository's newest run. A run on any branch or tag in the last 7 days prevents an idle reason. One grouped read for the page checks remaining idle candidates for older runs still queued or running. C8 chooses failed-then-running default log focus from supplied paths. C2 supplies ReadRequest.Purged from its audit record and PlannedSteps from the admitted plan. Purge is terminal log evidence only, with audited writer fencing and protected-evidence checks. |
| **Delta:** Sync | Publish only the exact current mirror head of one named non-default branch, including parked branches. Validate the branch first; copy its original accepted receive's capped head set into the durable intent, never a tracking ref sampled at sync. Refuse default, internal promotion/release refs and ambiguous selectors. |
| Publication | Runs with an explicitly selected workflow file never publish their branch. Ordinary release tags retain their publication path. Lock `(canonical repo, full ref)` cancelably, reread durable state, claim the attempt by CAS, then call C6's fenced push/read-back. Topic intents retain the original accepted receive's capped head set independently of refresh and of the live push lease. A live topic head must be an ancestor of the tested commit or belong to that recorded set; a deleted forge ref is created only when the receive recorded absence. Different refs proceed independently. Retry exact tested objects without rerunning work. Admin abandonment waits for the same ref's delivery to settle. A moved branch head abandons publication; its run stays passed. |
| Promotion | Promote one exact tested commit. Fresh main-branch policy (`uplinks_may_promote`) decides which uplinks may promote; there is no promotion approval grant. A moved target requires preparation and tests against its new head. Never force a promotion push; reprepare/test at most two successors, then ask to promote again. Fresh default-branch policy decides allowed skip-CI; known red refuses. |
| Issues | Small scoped task list with revision CAS, explicit claims and observed run activity. A list carries scoped view, priority and milestone facets, its total, the page offset and a cursor each way. CI issues cover the default branch (its pushes, passing promotion runs and, once its publication is delivered, a fast-forward promotion's tested run, counted as the branch's newest result) and schedules; optional workflow files, other branches and tags create none: newer red updates follow C7's person-owned-field contract, and a later pass closes, or the installation administrator with a reason. Assisted, cancelled, restart-cut or eviction evidence changes neither CI red nor green. Agents close manual issues explicitly. |
| Authority / enrollment | Every method uses the authority table below, not tool visibility. An uplink's scope lists upstreams (every repository under each) or exact canonical repositories; invitations may grant one repository. Repository grants never include neighboring repositories or upstream-wide issues. Uplink add, invite and scope replacement refuse omitted or empty scope; only an explicit `["*"]` grants all repositories. Invitation reservation precedes CSR verification; identity/scope come from approved invitation or current certificate. Enrollment redemption returns the server's SSH endpoint within the verified TLS session. Grants are exact file/step/path. Stored secrets and projected identities accept default-branch-only; lists and authority/run audit retain the condition and withheld reason. Identity condition changes replace the same tuple. Stored-secret condition changes refuse until revoke, deletion of every account copy, and regrant; secret put cannot silently remove a condition. Revocation works despite invalid unrelated grants and reports incomplete application. C10's per-repository barrier fences authority publication; a saved grant succeeds and reports its schedule resync as a separate warning. |
| Schedules / holds / backup | Delegate schedules to C10; manual force overrides only user pause. Select the live native identity and audit hold actions under a short per-run gate before dispatch; release that gate before native I/O so release never waits for an inspection command. List, arbitrary command inspection, generation-bound resume, equal-privilege run_patch and release remain. Commands may change files and downstream outputs, as the help states. Native results are authoritative; the original code is diagnostic text. Requesting assist leaves ordinary evidence. The audited exec marks Assisted before dispatch, including a failed dispatch. Finish applies [C5's evidence rule](c5-native-execution.md#accounts-and-holds) atomically; CI projection, promotion and publication refuse Assisted evidence, with the native skip and restart qualifications owned there. List and release do not mark. The inspection audit keeps kind, step, reason, argument count and the SHA-256 of the argument list, never the command arguments. C4's frozen eligibility excludes declared and resolved secret routes without certifying image or shared state. Assist stays off under [C5 Assist enablement](c5-native-execution.md#assist-enablement). Only one backup runs until its stream closes; another receives `backup already running`. The backup ServiceAccount actor may run only this snapshot, never another admin action. |

**Delta:** Promotion grants, reservations and consumption, trains, `prune_source`,
`tag_after` and bulk branch/ref deletion are retired. Exact-tested-commit promotion,
ordinary publication and single-ref deletion remain. Publication lists use creation time newest first, then descending ID, with exclusive ID cursors in that order. Release/tag rerun requires
admin authority and warns about repeated effects, without a `force` argument;
retain its other credential and terminal-attempt evidence checks.

### Administrator-only actions

Installation-wide admin means an admin key with no repository limit. Every
selected repository is checked too. Other scoped actions still check scope.

| Authority | Actions |
| --- | --- |
| Installation-wide admin | upstream add/list/remove/provide-key; repository add/verify/remove/archive/unarchive; admin access/public-identity/readiness/version/idle/audit-record |
| Installation-wide admin | uplink add/scope/invite/cert/list/revoke/rotate; secret access allow/revoke/dismiss; capability and PVC grant/revoke |
| Installation-wide admin | publication abandonment, run purge, installation-wide issue creation, manual-issue import and issue scope moves |
| Admin within repository scope | receive outbox, audit list, schedule pause/resume/trigger |

**Delta:** C9 owns static secret-store setup and checking. Grants change authority,
not store policies. C2 accepts secret bytes through its authenticated writer port;
the server's writer identity may write, delete or list step-secret keys only beneath
an account (`<mount>/steps/+/*`), never list the steps account index or read values.
C9's private delivery listener forwards a verified Pod's own reads without
widening that identity. The tool requires
an approved exact grant before writing; the human `secret put` flow grants first.
Administrator `access list` reports present, missing or unknown for each account an approved
stored-secret grant reads, using only key listings. Other callers and installation
materialization receive no presence facts. Saved approvals name missing accounts and
print the exact `secret put` command with the saved default-branch condition; a failed
check stays a warning on the saved approval and marks only its account unknown
with a complete reason of at most 40 characters; the list succeeds. Only the normal error-free empty-list response proves absence; routing
errors and malformed listings refuse the check. No values are migrated. Audit `secret.put.requested` before the write, using
only public selectors. A stored
value is reported as stored even if revoking the writer session fails.

**Delta:** A stored-secret revoke commits the revocation, narrows live authority
and attempts publication before deleting the exact path under both deterministic
CI and release accounts for the same repository, file and step. Each account's
delete is audited as a request with
public selectors and its tier before dispatch. A wildcard grant targets only its
two wildcard accounts; no other step, repository or path prefix is deleted. An
absent value succeeds. If either delete fails, the grant stays revoked and the
caller is told the value is still stored, with the public repair and repeat-revoke
remedy. Repeating revoke retries deletion even for an already revoked grant.
Dismissal is only for pending requests: approved or revoked tuples are refused
atomically with an `access revoke` remedy and no new receipt state. No retained
account binding or second cleanup path is added.

The service owns `InstallAdmin`, one audited call that records the install
administrator and replaces the install key, and exports its tool bindings for C11.

**Delta:** Issue unlock/close-many, trailer processing and branch-CI issue reconciliation
are absent; explicit locks expire and individual issue actions use revision CAS.

### Issue upstreams

**Delta:** Issue upstream names, including viewer scopes, must be registered in
this installation. Import refuses an unknown name with a reason and remedy
naming `repo add --upstream <name>` or `issue import --upstream <local>`.
Only an explicit import `--upstream <local>` maps a source upstream to a
registered local upstream; omission preserves the source name and never guesses.
Creation without `--upstream` uses the repository's upstream only when there is
exactly one. With none or several, refuse and name the available choices.
Every created or imported issue is visible to viewers scoped to its upstream.

### Manual issue import

**Delta:** `issue_import` accepts one neutral JSON Lines file for one-time setup,
only from an installation-wide administrator. Each file has a count header and
disjoint positive issue numbers. Validate scope and the complete file before
calling C7's [saved-issue contract](c7-durable-state.md#imported-manual-issues),
which owns preservation, replay, number allocation and limits.

Dry run checks each file and its conflicts without writes. Each file commits separately.
Name the bad line, known ID and remedy. Replay after a lost response. No prior database reader.
An administrator's `issue export` writes plaintext from a verified snapshot, with CI issues
as manual copies. Preserve milestones, labels, priority, due dates and explicit global scope.
Only write plaintext alongside an encrypted backup on request.

### Run and step projections

**Delta:** C3 calls C4 Prepare once with C5 hooks. C7 stores the immutable plan and native
attempts; C2 projects it without rereading YAML. Logical paths omit Workflow
prefix/retry suffix. Structural nodes do not count. Unreached static entries
stay pending; dynamic placeholders expand in place and terminal remainder is
unknown. Counts cover the full projection independently of paging.

**Delta:** Run status is queued/running/passed/failed/cancelled; native phase remains
separate evidence. display_reason carries at most 40 characters: a specific cause, or `No known cause. Open the log.` for a failed step with no other diagnosis or evidence; otherwise it is empty. C2 projects diagnostics for the current actor. A scheduling deadline formats the retained Pod wait as a human duration and names its effective limiting request (including the Argo sidecar), preserves only allowlisted scheduler constraints, and advises lowering the CPU or memory request to typical use (both when both are short); placement constraints receive constraint guidance. Without scheduling evidence, host assignment or a prior Running/terminal observation, a native deadline says `step timed out` with `Scheduling state unavailable` (`TestSchedulingDeadlineDetailReachesRunAndLogs`).
Public Detail and native timing use allowlisted typed facts bound to the recorded Workflow UID; only the selected step page reads receipts; Opaque native text is omitted from events, retained detail and fallback log metadata; useful scoped failure evidence is retained. Scoped run and step detail show C5’s UID-bound failure facts and "detail withheld: admin only" with "ask the operator for the raw evidence"; admins see bounded raw capture after event expiry. Own step output stays plain. Public records use snake_case and collection envelopes with
empty arrays. object_sha is accepted pushed identity; commit_sha is tested
checkout identity. No alternate verdict or SHA aliases. Publication has its own
pending/delivered/failed/abandoned state. Lost action replies never imply no work.

Release completion shows tag, commit, publishing run and PublicationReceipt
only from a delivered publication row. That same transaction emits
release.published. A passed run without that receipt remains passed, not released.

### Events and observation

**Delta:** The component recording a fact supplies its events in that same C7 call.
C5 records native progress directly; committed changes wake C2 waiters. Each changed projection writes
run.updated with the fact in one transaction, with no coalescing or dirty-revision
replay. Payload is `{run_id,repo,ref,object_sha,commit_sha,data?}`; unknown commit
is null. Optional step_count/steps_planned_exact appear together inside Data.
The existing event sequence supplies a monotonic projection revision and `run.updated:<run_id>:<revision>` deduplication, independently of run-control revisions.
Finish commits verdict, run.finished, pending publication and CI-issue changes
atomically; no crash window can lose their events or publication intent.
Native progress is observation, never an authority audit record.

**Delta:** After commit, coalesce scoped repository/run/upstream wake hints; silent observations do not wake readers.
Subscribe before every read; authority, removal and pruning invalidate affected readers. Reauthorize after the final read, including timeouts; discard the reply if scope changed.
At the service layer, join only simultaneous identical event/run/promotion reads within the same current actor and authority snapshot. Include canonical targets, scope, every filter, cursor, upper boundary and limit in the read identity; each consumer receives its own copy and reauthorizes delivery.
Keep shared reads within ten seconds independently of the first caller; one cancellation leaves other consumers active, and the last cancellation releases the read. Remove completed entries immediately. Matching committed generations exclude late joins to older reads; dirty empty pages and snapshots recheck authority and explicitly selected repositories before rereading, without resolving implicit catalogue scope; selector semantics belong to the read identity, while captured nonempty event pages retain their upper cursor and pending wake for continuation.
Event queries capture an upper cursor and filter scope/run/kind before their limit, at most 500 internally and 200 publicly.
Ref matching belongs to the same query owner. Advance past examined filter misses; never skip unexamined
matches. Pages carry events, next_after_id, latest_id, oldest_id, has_more and gap; hints never replace durable events.
A pruned cursor requires a snapshot. Progress retention is separately 24 hours
or newest 10,000, whichever removes first. Ordinary events are kept for 30 days;
C11 calls retention once a day. Streams and waits are observations only. Completion/timeout reads
durable state again. sync_status shows current native holders/waiters/stale units only, without stored intervals.

C7 owns the canonical acceptance, stored run and result values in
`internal/stateport`. C2 and C3 use those values directly. C2 `Decide` checks
caller authority, repository state and archive before sealing. Its `Accept`
adds audit and events and makes one store call, without rereading authority,
policy or grants. One batch includes runs, rejected admissions, deletions and
the receipt; deletion cancels active branch runs and records publication intent
in that same transaction. C3 never splits a mixed push into several calls.
C3 implements the service starter port for reruns, promotions and schedule
children; C2 never prepares, creates or recovers a Workflow.

**Delta:** Promotion uses one exact tested source and fresh main-branch
`uplinks_may_promote`. Retire promotion grants and their lifetime settings,
trains, prune-source, tag-after and bulk branch/ref deletion tools, arguments,
flags, records and dedicated events. Retain ordinary publication, promotion
status/history/retry and single-ref deletion. `promote_status` omits `grant_id`
and `source_count`. Admin release rerun warns without force; cancellation keeps force.

**Delta:** Across HTTP, MCP and CLI, run lists/counts/detail and nested
repository latest_run use the canonical admitted-plan projection: logical steps,
native attempts, stored counts, exactness, object_sha and commit_sha. Authority,
outcomes, step order and domain identities remain strict. Audit includes
authority and administrative records only; omit progress and retired
promotion-grant/train/prune/tag-after/bulk-deletion kinds, preserving retained
ordering, identities and chain validity. sync_status exposes current
holders/waiters/stale units without stored intervals or aggregate history. Each lock shows held/limit; each authorized holder shows its permit count and step names. Unreadable capacity is null; it never hides other locks.

## Allowed dependencies

[dependencies.json](dependencies.json) permits shared values and C2's issuer.
C2 declares interfaces for Git, persistence/audit, logs/holds, backup, admission,
execution and schedules. No concrete cache, Store, log store, controller,
installer or transport imports. C1 owns schemas and decoding; C11 owns composition.

## Invariants and budgets

- **Delta:** A zero actor has no authority. Check fresh scope before resolution, counts,
  prefixes, pages and metadata; hidden objects answer not-found. Installation-wide
  actions require an unscoped admin. Failures never fall back to bare/unscoped lookup.
- Store accepted facts, audit and events before effects; failure rolls all back.
  Client cancellation does not cancel accepted work. C3 prepares, creates and
  recovers through C5. Only confirmed absence permits Create for an unbound run.
  C11 drains accepted submissions before dependencies close.
- Publication attempt CAS precedes external mutation; preserve predecessor,
  accepted object and branch-head fencing. Five attempts use 2/4/8/16-minute
  delays; explicit retry resets the budget but retains a private attempted flag separate from the first attempt's CI sequence bound, including zero for empty history, so only the first-ever delivery skips the recovery preflight; topics still require their live-head policy check. Permission/policy failures are not
  transport retries. Recovery rearms durable retry times. C2 never retries a
  database operation; C7's busy timeout absorbs contention within caller deadlines.
- **Delta:** Typed inputs use C1's standard bounded decoder; null means absent. A supplied
  expected_revision is positive and checked atomically. Collect independent
  offenders; reasons/remedies fit 40/80/120 with detail separate.
- Long polls ≤10 minutes; run/log reads 10 seconds. Pattern scans reserve one
  per credential before one of two global slots. Branch counts are read on
  demand within two seconds, null if unread. Summary pages ≤100 steps; issue
  pages ≤50; events ≤200, repo/run filters ≤32 and Data ≤8 KiB. These bound
  server work, never execution capacity.
- Logs confer no success or replay authority. The Assisted mark from [C5's evidence rule](c5-native-execution.md#accounts-and-holds)
  disqualifies a run's evidence; requesting assist alone does not. CI failures use only the exact failed step's bounded excerpt.
  Purge keeps run/step rows, receipts and the immutable plan.

Core estimate: 4,000–4,800 Go lines, in runs/history, moving-refs and authority
slices. The first design built came out 1.8 times its paper estimate.

## Inspections

| Requirement | Inspection |
| --- | --- |
| [REQ-C2-001](REQUIREMENTS.md#req-c2-001) | `TestValidatedEnrollmentAndIdentityContract` (contract_test) |
| [REQ-C2-002](REQUIREMENTS.md#req-c2-002) | `TestAuditedAdministrativeEffectsContract` (contract_test) |
| [REQ-C2-004](REQUIREMENTS.md#req-c2-004) | `ui` (walk_step) |
| [REQ-C2-005](REQUIREMENTS.md#req-c2-005) | `TestTruthfulConcurrentHistoryContract` (contract_test) |
| [REQ-C2-006](REQUIREMENTS.md#req-c2-006) | `TestExactTestedPromotionContract` (contract_test) |
| [REQ-C2-008](REQUIREMENTS.md#req-c2-008) | `TestBoundedScopedReadsContract` (contract_test) |
| [REQ-C2-009](REQUIREMENTS.md#req-c2-009) | `TestAtomicGrantPublicationContract` (contract_test) |
| [REQ-C2-015](REQUIREMENTS.md#req-c2-015) | `TestNoPromotionBypassThroughSyncContract` (contract_test) |
| [REQ-C2-018](REQUIREMENTS.md#req-c2-018) | `TestCiIssueClosesAfterLaterPassContract` (contract_test) |
| [REQ-C2-019](REQUIREMENTS.md#req-c2-019) | `release` (walk_step) |

`TestBoundedScopedReadsContract` must also try unknown import upstreams,
explicit mapping to a registered local upstream, unknown viewer scopes and
creation with zero, one and several repository upstreams, then check visibility
through viewers scoped to the chosen upstream. It preserves the existing
bounded-read and per-credential capacity cases.

Grant publication inspections also use `TestSecretRevokeAfterReleaseRouteChange`,
`TestSecretDeleteFollowsFailedAuthorityPublication` and
`TestSecretRevokeRetainsFailureFromEitherAccount` for both tier accounts, ordering
and retryable partial failure; the atomic-publication test alone does not prove
the stored-secret delete.

The administrative contract includes `TestExactAdministrativeScopeContract` over
every action and scoped-admin refusal, audit failure rollback and concurrent backup.
Tests restart a waiter, adopt the same UID and submit missing work once from the
stored admission. Event tests commit between registration/read/wait, crash between
fact and event and check captured cursors/gaps. Publication tests fence a newer
head, moved promotion targets, retries and abandonment. Grant tests suspend all
parents before publishing authority and report incomplete revocation. The release
walk checks delivered tag/commit/run/receipt and exactly one release.published;
a passed run without delivery is not released. UI/log/source walks remain real
integration inspections, without credit from port fakes.

HTTP counts use the complete scoped run inventory. Container inventory and log
windows use the same authorized log preparation as tools. Revocation commits its
exact grant before publication; a failed publication reports incomplete application.
Authority publication has one fenced Publish operation and no cached-generation port.

Promotion selects the newest build.yaml branch result for its commit; an optional
workflow result cannot replace that evidence. Scan at most two 200-run pages;
after 400 optional rows, refuse with guidance to run a fresh build for the commit.

A resumed run (fix and resume re-runs the failed part of a failed run; its
write-once `resumed_from` is in the run origin) is no build of its commit either
way: promotion and the release build check skip it, so it never shadows the full
run, and it never counts as evidence. Selection by commit or ref (status, wait,
run get) skips it; only its ID names it. Every view says `resumed; not
evidence` in every state, passed included; its verdict stores that reason with
retry hint `none`, since an unassisted run of that commit may be active. An
Assisted run is never shown as plainly passed: a passed one says `assisted; not
evidence` in every view (rows without a stored reason too) and in its finished
event, and a failed one keeps its own reason. Recent-run marks carry the same
reason. Both reasons fit any reason cell whole (at most 22 characters); every
surface keeps them whole beside the status word and draws such a pass as other
runs that are no result (grey), never green; no new status, letter or colour.

Run get/list expose an explicit workflow choice as `selected_file` from the persisted
request, including refused admissions and reruns, without another admission read.

### Fix and resume

A terminal failed-run resume requires rerun visibility and fresh push authority on a non-default branch: `{id,commit}` names its exact pushed head descended from the failed commit; equal commits require a resumed predecessor. A live held attempt uses `{id,step,pod_uid,hold_generation}` under current resume authority, keeps the same run and returns its cycle sequence. A stale Pod UID or generation refuses before any cycle or dispatch. A live commit resume adds the exact delivered branch head to the live request and requires push authority, a new descendant and no superseding run. Commit, park the push, and resume with the full commit; patch and from_step are mutually exclusive with commit. Eligibility and secret checks precede the transaction; audit, cycle open/join and Assisted commit before explicit dispatch. Exec uses the same generation-bound cycle path. A failed fix remains held at the next generation; notices and run_wait continuation distinguish generations. Neither fix nor restart renews deadlines; restart observes exact receipts without redispatch. Abandon releases without rerunning. Cancelled, passed, release, tag, schedule and promotion runs refuse resume; the default branch refuses too. Passed resumed runs allow one explicit ordinary rerun and never authorize promotion or publication. Terminal retry finish data retains `resumed_from`; same-run assistance creates no successor. Assist is enabled for eligible branch runs by default under C5's lifecycle and secret-route guards.

Before a secret route, a hold claim records participation without asking for the
run ref's push right or running a repair. Exec and resume check that right
before repair dispatch. A live patch read runs no repair and asks for no
secret-route push right; the export checks below still apply.
`ContinueHoldResume` asks for no push right and dispatches no new retry. It only
finishes cleanup and unpauses the already accepted retry. Its safety relies on
initial `from_step` planning refusing any sealed plan with a secret route, as
`TestFromStepRejectsSecretRouteBeforeContinuation` checks.

Log purge preparation owns the single durable deletion intent; the service proceeds directly to removal and finish. Unknown completion refuses without changing logs, receipts or audit. Preview grants no deletion authority.

### Assistance patch read boundary

Run patch reuses run_hold_exec authority before and after each page and resolves
the run again inside the current repository scope. Revocation or scope changes
discard the entire response, including file names. C5 checks the current exact
hold generation and frozen eligibility; C6 composes its memory overlay with a
read-only held preview. A read neither admits an intervention nor changes SQL,
run state or helper lifetime. Terminal reads require matching sealed bytes and the server-checked digest in
the retained private checkpoint; collection and restart keep its 24-hour window.
No patch body enters events, notices, errors, audits, history, backups or a spool.

Export is scoped to the contributing step's sealed secret-route and exact grant facts,
including native environment/volume and declared secret-derived artifact taint. An unrelated
step's grant never blocks a secret-free contributor. Patch-only helpers return only the
server-submitted candidate, including retries; they never capture workspace bytes. Explicit
submissions also match server reconstruction. Secret-bearing workspace captures stay private.
Export-check failures never refuse sealing or resume: accepted resume Detail names each
blocked step, CLI shows it by default and web shows it beside acceptance. Combined export
requires every contribution; otherwise it names the blocker and offers other parts with --step.
A configured PatchSecrets resolver additionally scans the whole buffer and its parts, clears
values, and records checked digests without adding production value-read authority. Matches
refuse export with "patch holds a run secret"; unavailability restricts export only. The guard
makes no claim about transformed, encoded or undeclared values. Patch readers and exec share
current Push, repository, owning-identity and default-hold policy. Declared artifact taint already
restricts exec; undeclared flows grant no new audience and are not certified secret-free.

Run views read cycle metadata from C7: exact count, steps in first-cycle order,
current digest-chain metadata and bounded sequence pages with actors and fixed
causes. Each returned step has assist_count, assist_state and assist_detail from complete per-step facts,
independent of the cycle-page cursor. Hold listings only read. A held-step log read by an
exec-authorized SSH-bound pusher records a look after the final authorization check. A failed
receipt write is logged and the read can still succeed. Claim, exec, patch and resume open the
assist window. A claim's estimate sets its end within the existing hold limits. A new claim can
move the end, and the answer gives the helper's deadline. The first opening actor remains the
operator.
Default holds attribute opening only to agents allowed by the same pusher/admin policy
as live hold actions. The [hold vocabulary](../pipelines.md#ordering-retries-and-deadlines) applies to all run views.
Grey requires a currently held or running step in an active run. An ending receipt can
supply the wrench even when no assist cycle was opened. TestPickupRepeatReadDoesNotWrite,
TestPickupWriteFailureKeepsRead, TestPickupFinalAuthorizationRefusalRecordsNothing,
TestHoldUntouchedExpiryPollingDoesNotWrite and TestAssistWrenchFinalAndLiveStates guard this.
`TestAssistStateMultipleCycles`, `TestAssistStateAbandonAndExpiry`,
`TestAssistPickupReadsUseAgentPolicyAndSelectedStep` and `TestAssistStepCountsUseCompleteHistory`
guard derivation, agent policy, read authority and pagination. A log look uses the log owner's
resolved path or native attempt, so default focus and display names attribute only the selected hold;
`TestAssistLogPickupUsesResolvedSelection` guards that selection.
Lists and waits carry summary metadata; only run get carries cycle pages.
Statistics count each opened hold once, using the [opening definition](../pipelines.md#ordering-retries-and-deadlines).
A sealed patch or a cycle's attributed actor also proves opening. Reservations and refused requests do not.
Steps continued after a resume retain the released observed-continuation count, regardless of pass or
failure; terminal resumes require a resumed-step container start. Successful continuations
are a separate passing subset: passed live continuations and passed terminal resumes whose
steps ran. Neither count replaces the final unassisted run.
Statistics read a rolling 24h, 7d or 30d window, an RFC3339 run-start range (`from/to`, open
ranges end now) or one run from its start to now, whose answer equals its hold record; live
claims read current leases, so a past range end leaves them unknown
(`TestHoldStatsReadsOneRunOrTimeRange`, `TestAssistStatsOneRunEqualsItsHoldRecord`).
Tests: `TestAssistPatchEqualPrivilegeOnly`, `TestAssistPatchRequiresHoldExecAuthority`,
`TestAssistPatchReadDoesNotResume`, `TestAssistPatchMemoryLifetime`,
`TestAssistPatchMetadataOnly`, `TestAssistPatchRefusesRunSecret`,
`TestAssistPatchPagesBindDigest`, and shared cycle_pages in MovingStateContract.
The release enables the single shared assistance gate; patch reads retain these authority checks.

The held-step agent loop fixes, explicitly reruns and repeats without intermediate commits.
Read the complete combined patch at the last hold, confirm its final digest, show it to the
person and make one fix commit. Its push requests an unassisted full run; only that exact
commit's ordinary pass can promote. Patch reads reuse current hold-exec authority on every
page. The read never resumes, releases or marks assistance. Eligible branch runs can use assist by default
under C5's lifecycle and secret-route guards. `TestPatchCommitStartsUnassistedEvidence` decides the fresh evidence boundary.

Run get and wait expose unarmed_steps from frozen admission decisions, with step, name and
reason (at most 40 characters). Hold list includes these as non-actionable entries without
Pod identity or generation; they never enter live discovery, pickup or hold selection.
Terminal holds_drained accounts for observed hold notices; unarmed reasons remain visible after
native Workflow collection or lookup failure. Failed live reads contribute no actionable rows;
without frozen reasons the lookup error remains an error. TestUnarmedHoldListSurvivesCollectedWorkflow
and TestUnarmedHoldListSurvivesNativeLookupFailure check the production adapter.
TestUnarmedReasonsOnRunGetHoldListAndWait and TestUnarmedTaskReasonsSurviveDrain guard this.

### Issue labels and milestones

Optional authored short_title is one line of at most 60 Unicode characters; empty clears.
Lists prefer it; detail and hover retain title, search matches both, and revision,
claim, audit, budget, import, export and backup rules are the same as for title.

Existing issue tools create manual issues or milestones and edit labels, milestone
links and milestone-only due dates. Labels replace the whole list; empty sets
clear labels, zero clears a milestone and an empty date clears due. Revision checks
cover the whole edit. Labels normalize to a sorted set of at most six 20-character
ASCII labels using letters, digits, spaces, dots, hyphens and colons. Milestones
span one upstream's repositories; global milestones require an unscoped administrator.
List filters include issues in a parent's child milestones and scope every row and count.
Milestones appear only with kind=milestone. Open issues require an open milestone,
including when reopened; closed milestones refuse new open links.
Manual issue creation accepts a repository; milestone creation has no repository.

### Push ownership boundary
For `:push`, issue reads recheck the live claim before delivery; append checks the same claim owner in the mutation transaction. Released, expired, foreign and unclaimed issues refuse with a parked-push remedy. Own-run hold tools retain native identity/generation, secret-route, current authority and audit fences; explicit and default offers use the same owner check. Existing passive run/log reads remain unchanged.

### Hold participation

Hold participation is computed when read from the assistance audit, current helper clock,
transport session ends and live run/event observations. Browser reads neither watch nor open holds.
The existing reason line carries `hold_reason` consistently in run get and hold list.
`run_hold_claim` uses inspection authority and audit, opens the hold and records the session's
label, host, optional one-line 80-character note and estimate. The estimate sets the hold's end;
the next exec, patch or resume restores the full assist window, and running work is never cut off.
Concurrent sessions may claim. The helper shortens an estimate to fit the available hold window.
One generation-bound `run.hold_ended` fact records the [hold ending](../pipelines.md#ordering-retries-and-deadlines)
and any release category and reason. Event watchers and continued held waits return it before
the run verdict. Statistics count claims
and holds with a recorded end past an estimate. TestHoldClaimsRetainBothParticipants,
TestWorkAfterEstimateRestoresAssistWindow, TestEstimateNeverCutsRunningExec,
TestHoldEndActionsNotifyEventAndTaskWatchers and TestHoldNoticeReceiptRequiresSuccessfulAnswerWrite
pin the boundary and delivery, including failed writes and passive browser reads.

Hold observations marked with `_meta["io.oberth/observer"]=true` leave participants unchanged.
CLI hold actions and waits send the unverified agent and host label. Blocked holds are recorded
when reported by native execution, with the native actor; hold listing writes nothing.
Stats split unopened holds by an existing told receipt for the exact native hold identity,
and name holds with an exec, sealed patch or resume without inferring a repair attempt.
Minutes not repeated sum run start to hold for resumed-and-passed steps with measured times;
the same row names the upper bound and the clean run still due for each resumed run.
Participant coverage is explicit. TestHoldStatsNoticeSplitUsesDurableDelivery,
TestHoldListBlockedNeverWrites and TestNativeReportedBlockRecordedBeforeAnyList pin these facts.

Generation facts stream all indexed audits with bounded memory. `refusal_count` is the
complete total; `refusals` contains the latest 128 entries, or the latest suffix fitting
an existing hold-end event. Receipt deduplication retains actor, label, host and session;
participant display merges sessions while preserving first-action times.
Refusal totals include a live patch read rejected while a source inspection is running.

## Issue work and run list fields

**Delta:** Issue views derive work from leases and live runs. The `work_status`, `waiting_reason`,
`waiting_detail` and `working` fields are retired. Issue reads return the current record in full.
Issue lists no longer accept `stale_after` or `active_stale_after`.
`oberth issue update <id>` edits issue metadata and accepts `--expected-revision`.
Run lists use repeatable `repo` selection in place of `repos`.
Run list views are `all`, `running`, `held`, `failed-today` and `passed-today`. The `history` view is retired.
