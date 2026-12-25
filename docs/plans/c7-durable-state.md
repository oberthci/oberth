# C7 — Durable state

## Purpose

C7 persists canonical identities, accepted work, authority, obligations and evidence. It
makes every fact atomic with its applicable audit record and events. It provides bounded,
consistent reads and verified database snapshots. It does not schedule work, execute
dependencies, derive steps from logs, classify native failures, perform source delivery,
push refs, apply infrastructure or own public transport. C2/C3 decide actions; C4/C5
supply admitted plans and native evidence; C6 and C8 own source and log bytes; C9 owns
installation and maintenance.

## Owned data and public contract

C7 also owns `cmd/oberth-store-backup`, the stopped-server backup/restore helper. C7
also owns test-only `internal/testdb` and `internal/storetest`, which production
packages never import. C9 consumes the helper’s bounded process protocol through
stateport; it is not an importable transport or another server composition root.

The [Shared contracts](README.md#shared-contracts) are normative for shared admission,
plan, step/attempt/count, failure/retry, actor, source, Git, event, identity and
runtime-configuration types. Local descriptions below specify component behavior and use
those definitions; they do not define rival DTOs.

`Store` exposes context-bearing typed operations, not a public SQL handle. `Options`
carries immutable protocol configuration, busy timeout, backup bound and clock. Public
records use shared domain types; C1/C2/C11 own snake_case DTOs, HTTP, MCP and CLI. The backup helper is the only C7 command; no public endpoint is introduced. Not-found, invalid input, invalid transition,
ambiguity, lock conflict, unavailable database and schema refusal remain
distinguishable.

| Owned records and keys | Required contract and evidence |
| --- | --- |
| Upstreams and repositories | Durable repository ID plus unique `(upstream_id,name)`; canonical `upstream/org/repo` selectors. Ambiguous bare names refuse. Registration prevents org/name trust-domain collisions. Archive retains history and refuses new work; removal refuses referenced history. |
| Uplinks, credentials, scopes, certificates and invitations | Fingerprint, actor, admin flag, upstream/repository scope, credential digest/expiry/revocation and public SPKI bindings. Never store bearer plaintext, private client keys or fetched secrets. Enrollment consumes its invitation and commits every identity binding and audit record together. Scope and revocation are read fresh. **Delta:** store explicit `kind` and `park_on_push` per selected key, audited; the key push policy fixes operator/installer `park_on_push=false` (always run) and agent `park_on_push=true` (park unless `oberth.run=1`); rotation preserves kind/policy. |
| Runs and receive receipts | Exact repository, actor, ref kind/ref, `object_sha` (accepted object), `commit_sha` (tested checkout), trigger, release flag, schedule entry, explicit workflow selector and immutable history sequence. Receive ID deduplicates the original decision; reused IDs with different contents refuse. Acceptance takes several runs per push and commits the batch, receipt and attribution together. It may record a failed run with findings and no prepared admission; that record cannot submit work or load source. Branch deletion commits cancellation and propagation obligations with its receipt. Sequences order history; they grant no execution capacity. A recent-runs read walks the repository's history index for at most 20 runs per named repository and refuses an unbounded list or one of more than 200 names. |
| Run binding and cancellation | Submission name/binding, uncertain-create settlement and rerun lineage. Cancellation alone writes stop/terminate obligations and persists actor and accepted strategy; Terminate never regresses to Stop. Publication ownership takes precedence over run recovery. |
| Inspection attribution | Keep resolved AssistRequested as display/arming intent and AssistDefault as the armed default-offer origin in existing origin JSON. No fallback note is stored or derived into run lists. Assist atomically audits an exec and marks Assisted before native dispatch, including a dispatch that fails. The inspection audit keeps kind, step, reason, argument count and the SHA-256 of the argument list, never the command arguments. C7 applies [C5's evidence rule](c5-native-execution.md#accounts-and-holds) in the finish transaction, saving Assisted with the native evidence. C5 owns the qualification and native retry/resubmission boundary; [Assist enablement](c5-native-execution.md#assist-enablement) owns activation conditions. |
| Native evidence | Step rows keyed by `(run_id,node_id)`, with boundary/template identity, phase, message, Pod name, timestamps, exit availability, grant evidence, the native never-run skip, Pod-restart, retained replacement and Pod-continuity facts, and retry ancestry. Retain raw nodes/attempts separately from logical steps. Credential evidence cannot be declassified; missing evidence stays unknown. C5 supplies observations directly. A single native_timing table retains Workflow/step receipts and the private detail dictionary outside evidence generations; writes are silent, bounded per run, and preserve control revisions. |
| Promotions and publications | One exact tested source, target/base/result/tree and retry lineage. Publication intent binds exact object, predecessor, actor, attempt count and retry time. Receipt, run, promotion, single-ref deletion and issue work settle atomically. A delivery reply is not status authority. |
| Issues and repair projection | Manual/CI/milestone identity, scope/repository/branch, title, body, labels, milestone, due date, occurrences, state, priority, revision, timestamps, explicit coordination locks, CI work receipts and green receipts. Reads leave claims untouched; a list reads its page and counts from one snapshot. Revision conflict rolls back the whole mutation, including lock renewal; real metadata changes advance revision. A failing run preserves a person's title and lock on a native CI issue. |
| Authority | Exact repository/workflow-file/step/secret grants with an optional default-branch-only condition; secret declarations are computed on demand, never stored. Admission retains the withheld reason as evidence, not a new run or step status. Preserve repository capability grants and repository/tier PVC ownership. Accounts follow C5's release-authority contract; no configured release-role mapping or repository-wide account override is stored. Grant mutation and audit append share a transaction; revocation never silently transfers PVC ownership. |
| Source binding | Store the sealed prepared admission with each run admitted for execution and record its native Workflow name/UID once. A failed receive record may have no admission or native identity. Re-pinning reads those facts after restore; the run record contains the source facts needed for recovery. |
| Audit and observations | Hash-chained audit actions; repository archive and schedule pause are projections of audited facts. Step/run progress, retained agent events and native lock observations are not audit records. Authority changes, administrative changes and authenticated receive refusals enter the same audit chain, including SSH scope denials and failures before cache admission. Refusals keep trusted actor/repository, the first sixteen refs and old/new object IDs plus an omitted-update count, the first known file/step and reason code; no error text or workflow bytes. Details stay within 384 KiB; selectors that still exceed the bound are explicitly omitted while the denial and update count remain. Per actor/repository, eight detailed refusals per minute are followed by coalesced counts on audit reads, window rollover or server shutdown, at most two summaries per window. Pending counts are volatile until appended; at most 1024 active scopes are retained, and capacity or writer failure is reported. Accepted pushes are unchanged; audit_list retains repository scope. Purge records preserve run identity and receipts. |

Observation Tasks retain owner, canonical target, predicate/baseline, deadline, bounded notice continuation and immutable terminal reply.
Schema 6 upgrades transactionally by adding the observation table and quota/expiry indexes; existing records and audit remain unchanged.
Task writes are silent bookkeeping and never change run state, holds, scheduling or audit.

### Admitted steps and observation events

**Delta:** persist C4's bounded immutable plan from the same prepared admission result
used for submission and audit. Its logical key is the native invocation path without
Workflow prefix or retry suffix. The plan contains entries, exactness and a bounded credential reason; no commands,
credentials or full native spec dumps. Store the digest in the audit binding, not the
full plan. Identical replay is idempotent; changed plan/revision/binding refuses. Native
scheduled-child admission commits the plan with its parent/child proof and run row. A conditioned child proof also binds the original suspended parent spec digest for crash recovery.

**Delta:** Store `step_count`, `steps_planned_exact`, `steps_pending`, `steps_queued`,
`steps_running`, `steps_passed`, `steps_failed`, `steps_skipped`, `steps_unknown` as
columns, updated atomically with the evidence that changes them. Lists omit plan bytes
and never decode all plans/nodes for counts. Detail reads omit the sealed Workflow and use one consistent
plan/evidence snapshot; observed steps use their saved projection. Dynamic expansion changes the projection, not the immutable
admitted plan. Unreached entries create no execution rows. Finished runs resolve the
dynamic remainder rather than leaving it pending. Store C4’s capped result; C4 owns
collapse-to-placeholder behavior and never refuses admission for plan expansion.

Store applies C2's ordinary event retention separately from progress retention.
Events retain monotonic IDs, dedupe keys and ascending exclusive `after_id` reads. The
eight-kind envelope is pinned in [Shared contracts](README.md#shared-contracts); scope
IDs and dedupe keys stay internal. **Delta:** implement C2's [Events and
observation](c2-service-actions-and-history.md#events-and-observation), including
a projection revision and its event written with the fact, plus separate progress retention. Preserve
cursor order and replay across restarts; notices never authorize work. The fact writer
supplies the events; C2 owns reconnect/reset semantics. Committed facts supply bounded scoped hints and subscription generations, including control changes without events; rollback/no-op stays silent. All matching generations advance before any hint is signalled, even through a pending hint, and disappear with their subscription; they support C2's in-flight read identity without another notification registry.
Identical raw event queries and catalogue expansions share SQL work by complete
filter and committed generation, including staggered viewers after the first read.
Before reuse, a read-only `PRAGMA data_version` check on the existing single idle
connection observes commits through other handles/processes. Its lease covers
version comparison; a changed version or replaced physical connection advances
the generation. Failed/cancelled checks return no cached facts. This adds one
prepared check per public read, with no schema object or polling worker.
Each raw working set retains at most 16 results and 4 MiB of charged data; a newer
committed generation discards the previous set. Excess results share only overlapping
reads. Consumers receive detached copies and retain their own read budgets if the
first reader cancels; errors and cancelled reads are not retained. These rows grant no authority; C2
keeps its independent actor binding, projection and final delivery checks.
Use endpoint-seek bounds and run/kind filtering before the page limit; ref matching shares this query owner. Silent internal observations bypass notifications.

Bounded queries supply lists, a run by exact commit or ref, pending publications
and upstream details needed by consumers. Declarations are not a stored fact.

### Imported manual issues

**Delta:** C2's neutral-file import preserves issue numbers, open/closed state,
text, original authors, timestamps and ordered history in the ordinary issue
records, with an imported mark and provenance. It creates no synthetic run,
CI selector or CI reconciliation obligation. Native issues and imported manual
issues share the same later read, edit and close paths.

Commit each file's manual issues, milestones, receipt and audit in one transaction.
Reject conflicting IDs. Preserve membership links and validate them before commit.
A receipt identifies the exact imported record set so a lost-reply retry confirms it
without overwriting later edits. Advance number allocation above the maximum imported
number in the same transaction. Lower numbers cannot move allocation backwards.
The exporter puts parent milestones before the records that refer to them.
Import all parts before native writes to avoid conflicts with unimported numbers.

A file and its encoded request each fit 1 MiB; a record line and the complete
public issue, including provenance and history, each fit 128 KiB. The complete
issue budget is checked at the single save point for import and ordinary writes;
a refusal rolls back the whole mutation. The importer never truncates or raises
these limits. C2 owns the
[import action and its product boundary](c2-service-actions-and-history.md#manual-issue-import).

### Baseline and backup

**Delta:** The current baseline is schema 16, with only current records, constraints
and query indexes and no configured release-role records. The append-only, metadata-only `assist_cycles` table starts empty at migration. Sealed patch metadata is selected by the verified before/after digest-chain head, independently of cycle sequence; a disconnected chain, fork or loop is unavailable. Repeated and empty patches still advance a unique fold link. Blocked attempts do not hide an existing sealed head. `TestMovingStateContract/assist_cycles/patch_release_order` runs on real and fake stores, including the exact head reader. Only digest, size, file list and state reach patch history, with no patch bodies. Schema 33 adds a nullable fix SHA to each cycle for commit-backed dispatch. Retention commits an archive-body trim fence with the same protection predicate as purge before unlinking; dependency admission checks that fence through the existing archive chain. Assist audits have a partial index on the exact native cycle identity and audit order. The pickup migration groups that indexed history once. Current-schema opens add no persistent schema objects. Existing receive receipt JSON retains all accepted old/new ref values and at most 16 replaced heads, including parked and no-pipeline pushes; inherit only when the old object equals the previous accepted new object. A disposable connection-local index rebuilds from those receipts for sync. Run publications copy their original receive's set into private durable evidence, separate from the live lease; schema 12 migrates transactionally to schema 13 for native timing. A layout pin for each
schema number pins its lineage by layout; the matching pre-upgrade reader and archive or storage copy recover to a separate empty volume, losing post-backup history; timing receipts survive event pruning and log purge. A changed layout requires a new
number. Open applies numbered forward steps in one transaction, preserving immutable IDs,
receipts and grants; the full audit chain and head are verified before commit. A gap refuses read-only and names the source schema's upgrade release; newer schemas refuse. Supported older backups verify their frozen layout without migration; unsupported versions name their reader release. Each step has a previous-code
fixture proving complete record reads and unknown-ID refusal; the release guard requires both.
Its named coverage test must run and pass. Current-schema opens only verify; creation and maintenance stay distinct. A missing admin database is never created.

Database snapshots pin a committed read-only view, include committed WAL state, verify
schema, integrity, foreign keys and audit before emission, and stream a bounded
manifest/member archive owned and encoded by C7, not by the shared state port. The port
carries interfaces and facts, not an archive format. `BackupReport` exposes only
`schema`, `audit_head`, `integrity`, `foreign_keys`; members carry `name,size,sha256`.
[C9's backup contract](c9-install-and-upgrade.md#backup) owns age-format
encryption and safekeeping; its [command inventory](c9-install-and-upgrade.md#owned-data-and-public-contract)
owns the shipped maintenance surfaces. C7's offline helper uses the same age
format and verifies schema, integrity and the local audit chain before replacement. Snapshot inspection reads unlinked private files, so no plaintext name outlives the process. Run history starts fresh. Cutover
is a one-off operator procedure outside the product.

C7 owns canonical run, acceptance, branch deletion, query and event values in
`internal/stateport`, including the fake/real contract suite. Consumers declare
small ports over these values. One `AcceptBatch` transaction records runs, rejected
admissions, branch deletions and the receipt with audit and events. It cancels
active runs on deleted branches and records their exact publication intents.
No promotion grant, reservation, consumption, train, prune or tag-after table remains.

## Allowed dependencies

Store uses only the shared C7 allowlist in [dependencies.json](dependencies.json), its
embedded SQL driver, pinned concurrency helper and local filesystem primitives. It implements caller-owned
persistence ports over shared values; there is no C6-owned source persistence port. C4
pure values come from admissioncontract and stepmodel, not a validator runtime. Canonical names use reponame; source bindings live
in the stored admission and native ownership in the run. No native clients, repository
process, log reader, service, transport, installer or schedule
reconciler may enter Store. Its separately owned backup executable is
a bounded leaf adapter, not a dependency of Store.

## Invariants and budgets

1. One writer, WAL, foreign keys and full synchronization; bounded reads use read-only
   connections with fresh snapshots. Eight ordinary read connections and two audit-scan
   connections retain idle connections within those same bounds and remain separate from reserved authentication, readiness and idle readers.
   Token identity and scope share a transaction; that same read requests optional use accounting only when its once-per-minute timestamp is due, avoiding unchanged writer transactions. Authentication reserves four readers,
   with at most three calls per protocol so one protocol cannot consume the reserve. No
   authorization cache or immutable live reader. Default busy timeout is five seconds;
   caller deadlines bound waits. Shutdown releases the Store mutex before joining
   workers, draining pools and checkpointing.
2. Commit every fact, its applicable audit record and its events in one transaction;
   abort all on failure. Run finish includes publication intent and its events: no
   separate event write may lose work after a crash. Step/run observations are
   progress, not audit actions. No unaudited authority or administrative mutation.
   Reads, telemetry and observations add no authority. Enforce
   credential expiry exactly; refuse removal of the last active unscoped admin. Audit
   domain and schema identity are immutable configured tokens of at most 128 bytes,
   never inferred from rows. Append the next hash using the stored head in the same
   transaction; do not scan or verify the chain for each mutation.

3. Verify the local hash chain on audit reads, backup and restore. Corrupt history, including an
   unparsable audit time, refuses that read or recovery; a busy or cancelled read answers unavailable.

   **Delta:** External audit witness support is dropped; no external witness.

4. C5 verifies ownership of existing Workflows. Only confirmed absence permits C3
   to submit an unbound run once from the stored admission. Read errors leave it
   unbound. Cancellation obligations survive lost replies. A stale completion
   cannot clear a newer obligation. Pending publication remains its owner's
   responsibility. C7 applies [C5's evidence rule](c5-native-execution.md#accounts-and-holds)
   atomically with finish. C7 persists one typed
   failure/retry record produced by C5 and projected by C2; human wording cannot decide
   eligibility (**Delta:**).
5. Terminal identities, admitted bindings, grants and receipts keep their
   immutability/monotonicity guards, including the native Pod-restart fact. All step inputs validate before writes; batches
   commit at most 128 rows with no total node ceiling. A partially completed batch
   sequence never claims complete terminal/replay evidence. Missing exits, grants or
   attempts cannot become success or replay permission.
6. Publication attempt CAS happens before external mutation; intent retries do not
   repeat a push or Workflow Create. Preserve five publication attempts and persisted
   backoff, exact predecessor/tag object and atomic finalization. Store the attempted flag separately from the immutable CI sequence bound in existing publication JSON without changing the durable schema; decode existing private attempt metadata into that flag and normalize the old empty-history sentinel to zero.
   Abandoned intents stay terminal. C2's per-repository/ref coordination must not weaken
   these checks or become a global execution gate.
7. Scope/filtering precedes pagination, totals, prefix resolution and metadata decoding.
   Empty explicit scope means no repositories. Preserve stable history cursors and
   consistent owner/status reads. Index actual predicates and ordering. add the receive
   lookup index on `(repo_id,ref_kind,ref,created_at)` with tested tie ordering. Prove
   index use with query plans.
8. Bound server records, not authored workload resources. Plans: C4’s 2048-entry / 1 MiB
   representation cap, with inexact placeholders. C7 validates that constructor
   contract; it does not impose a workload cap. Full step diagnostic detail is stored
   separately; capability JSON: 16 KiB. Event pages: internal scans 500, public C1/C2
   pages 200; summary follows the public message contract; data: 8 KiB; dedupe key: 512
   bytes. Retain bounded observation windows, separately for progress. Purge removes evidence bytes
   only after durable intent and repeated protection checks; run/step rows and receipts
   survive.
9. Snapshot default is 1 GiB, hard maximum 4 GiB; zero selects default, never unlimited.
   Stream large members. Private staging uses 0700 directories next to the database.
   Reserve snapshot allocation plus max(256 MiB,snapshot/4) and 64 KiB metadata; recheck
   around every 128-page step. Sparse file length is not allocated capacity. Serialize
   snapshots sharing a parent directory; cancel, clean partial output, preserve
   write/cleanup errors and sweep owned unlocked staging before startup I/O. Refusal
   names measured space and remedy. Inspection never migrates the source database.

## Inspections

The requirement sentence is the inspection contract. These inspections are planned.

| Requirement | Inspection |
| --- | --- |
| [REQ-C7-004](REQUIREMENTS.md#req-c7-004) | `TestLocalAuditChainContract` (contract_test) |
| [REQ-C7-009](REQUIREMENTS.md#req-c7-009) | `TestNonwideningDurableIdentityContract` (contract_test) |
| [REQ-C7-011](REQUIREMENTS.md#req-c7-011) | `TestTransactionalEvidenceUpdatesContract` (contract_test) |
| [REQ-C7-019](REQUIREMENTS.md#req-c7-019) | `TestNonblockingAuthenticationTelemetryContract` (contract_test) |
| [REQ-C7-020](REQUIREMENTS.md#req-c7-020) | `ui` (walk_step); `TestIssueImportDryRunReplayAuditAndSequence` (contract companion) |
| [REQ-C7-021](REQUIREMENTS.md#req-c7-021) | `TestSchemaNumberPinsBaselineLayout` (contract_test) |

The schema inspection pins each numbered baseline's complete layout and requires a
new number for a changed layout. `TestRemovedReleaseTablePreservesDatabase`
also proves that adding a removed release-role table refuses open with the
data-preserving release or verified-backup remedy, even when the schema number still matches.

`TestTransactionalEvidenceUpdatesContract` must include the native CI failure
case in the Issues and repair projection contract: a person's lock and title
survive, alongside the revision and audit checks.

The import contract tests in `internal/store/issue_import*_test.go` exercise
atomic storage, replay and number allocation. The service's
`TestIssueImportContract` uses the real store and its fake;
`TestIssueImportExactLineAndFileBounds` and
`TestIssueImportEditBudgetIsAtomicAndComplete` check the complete bounds.
The UI walk still checks the ordinary issue view and later edits.

The import inspection loads disjoint numbered files, injects a conflict and an
oversize record to prove whole-file rollback, replays a committed file after an
edit and checks the next native number. It verifies the common complete-issue
bound on import, append and update without losing a prior record.

The local audit inspection changes one chain entry and proves read, backup and restore
refuse it. Instrument normal mutations to prove they perform no chain scan. `TestStoredAdmissionRestoresKeepRoots` verifies durable admission and write-once
native identity after restart. `TestTransactionalEvidenceUpdatesContract` uses
independent writers, a stale revision and injected write/audit/event failures.
It proves fact, audit, events and terminal publication intent commit or roll back
together, and observations create no audit rows. Acceptance tests use multiple
runs in one push, roll the whole batch back on failure and retain a failed run
with findings but no fabricated admission or plan. `TestRealAdmissionRecordsAfterGateAuthorityAndArchiveChange` seals with real C4,
then changes key scope, revocation, grants and archive state before acceptance.
The stored seal still records and replays; only this test seam may import C4.
C9's backup inspection tests exercise C7's archive format and database snapshot
contract. C7 tests cover committed WAL, fsync failures and independent-handle
competition.

## Retired terms

**Delta:** Source custody tables → stored admission and write-once native identity;
transplanted migration catalog → numbered forward steps; per-mutation audit verification →
read/backup/restore checks.

### Fix and resume

Terminal retry origin JSON stores resumed_from, resume_uid and the accepted resume_plan
write intent. workflow_uid stays empty, preserving workflow_identity uniqueness. NativeUID
returns resume_uid for a resumed run. Insertion marks Assisted and serializes successor
acceptance through run_ref in the writer transaction. Ordinary unbound recovery excludes
resumed_from; native retry recovery owns it. Live holds instead retain the same run and
native identity: audit, cycle open/join and Assisted commit before explicit dispatch.
No predecessor finish, relabel or pushed-checkout handoff remains for live holds. Schema 9
stores only immutable cycle metadata, never patch bodies. Count attempted interventions,
including no-exec resume and unknown dispatch; multiple execs can share one cycle. Even a
zero-cycle Assisted run is never evidence. One reviewed patch commit starts an ordinary
unassisted full run with no inherited overlay, cycles or resumed origin.

Read-only operator metrics retain bounded latency buckets for writer-slot/SQLite-lock acquisition, transactions, event queries and committed-change channel fan-out, plus reader-pool waits. Fan-out is server publication time; it does not measure client notice. No actor, repository or run labels are emitted.

A pending purge intent fences new publication, retry, promotion linking, inspection, obligation and resume protection in the same writer transaction. Resume checks physical ancestors and refuses unknown or cyclic lineage, including completed purges whose bytes are gone. Completed structured evidence may still support ordinary publication. Existing protection and active, held or uncollected resumed descendants block a new intent; inspection-requested archives stay protected until completion is proved. Read-only log protection previews use the same retained predicates as transactional purge checks, including pending promotion sources, linked promotion runs and inspection requests, without granting deletion authority. Repeating begin or completed finish reuses the receipt without duplicating audit. This fence alone grants no deletion authority; native archive handoff and complete receipt transfer are required before destructive admission.

Archive generations, native handoff identities and sticky completion uncertainty live on the existing run row. Failed log-volume callback registration records that uncertainty in SQL before delivery continues; later writes and restart cannot erase it. The existing 6-to-7 observation migration remains unchanged. The numbered 7-to-8 archive migration preserves schema-7 observations and old records and extends purge with a versioned immutable infrastructure snapshot, original file identities/digest and begin/completion times. Before a new writer generation, a transaction clears handoff and refuses every existing purge fence on the run or any physical ancestor. A terminal descendant remains protective until its own affirmative archive handoff; once settled and unprotected, it permits an ancestor purge, whose fence then refuses new descendant writers or carried resumes. Native collection commits handoff before releasing its finalizer; missing native evidence without handoff grants no eligibility. BeginArchivePurge atomically checks handoff/protection and transfers the complete bounded index receipt set, including successful deliveries, into the existing purge row. Backup and restore retain it independently of native GC or index removal. No snapshot is duplicated in audit. Qualified production preparation checks 8 MiB of available state space and an available inode, then transfers the receipt before removal. The existing snapshot column also holds bounded removal progress separately from the immutable proof and infrastructure set; progress updates never rewrite either retained field. A refusal before removal supplies no progress and preserves the existing remaining-file and directory-durability facts; an unsynced finish requests reconciliation with the same purge command. Transfer, removal and progress updates reserve the 2 KiB metadata allowance for receipt identities, bounded progress and timestamps before unlink; oversized earlier transfers remain intact. Versioned finish requires known absent names and recorded directory-sync success. Interrupted or uncertain commits remain pending for the next authorized command; completed repeats append no audit. Unknown or cyclic physical lineage refuses a new transfer. TestPurgeProtectionOrdering, TestPurgeProtectionConcurrentWinners, TestPurgeCrashMatrix and TestPurgeWriterIsolation exercise real files and SQL; TestPurgeTransferBudget measures a maximum-size transfer against the proposed headroom. This measurement does not qualify an operating retention policy.

Assistance history returns per-step counts and latest outcomes with its ordered step summary.
The grouped query computes them over all cycles, independently of cycle paging; these are
derived metadata, not durable columns. Pickup opens one generation-bound cycle attributed to
the reader; audit records the same actor and time. The first pickup, exec or resume claims the
operator and counts as assistance. Reservations wait for pickup or dispatch. Once attributed, repeated reads use a plain cycle lookup and preserve audit head and revision.
Untouched abandon/expiry creates no cycle, count or Assisted flag. A separate hold_excluded
origin fact preserves the existing evidence exclusion at finish. Schema 10-to-11 permits
an empty operator and repairs pickup attribution from existing audits without rewriting them.
TestAssistPickupDurableAndIdempotent, TestAssistUntouchedAbandon, TestSchema10To11PickupActor,
TestSchema11RepairsPickupOperators and TestAssistLatestOutcomeBeyondHistoryPage guard these
facts. The shared cycle_pages contract checks counts beyond 200 cycles and isolates maps.

A requested but never-held assist run remains ordinary evidence and is purgeable. Retention and archive handoff protect recorded assist cycles. The verdict transaction also excludes any run with an assist cycle or run.held event, including out-of-band reruns and tolerated failures after abandon or expiry. `TestNeverHeldAssistRequestCanBeArchivedAndPurged`, `TestRecordedAssistExcludedInVerdictTransaction` and `TestAssistCycleCommitSurvivesCrashBeforeDispatch` guard these facts.

Assist-requested metadata lookups project only the sealed plan alongside history metadata;
ordinary lookups omit it. No workflow body is decoded for these arming diagnostics.
TestUnarmedPlanMetadataSurvivesInvalidWorkflow guards both paths.

### Issue milestones

Milestone links, labels, short_title and due dates stay in issue JSON, without a
new table, column, index or migration. Writes validate scope and one-level nesting
in the transaction. Graph edits check children with EXISTS; other edits do not
scan children. Closing refuses open descendants; deletion refuses linked children.
Scoped list rows and counts share JSON descendant and label predicates, excluding
milestones unless explicitly requested. Backups preserve the workspace fields.

### CPU sample history

Optional CPU seconds and wall seconds live in native_timing JSON and follow its
existing bounds, backup and 30-day retention; no schema migration is required.
History uses five valid samples from distinct finished runs scoped by repository
and projected step name. If a name repeats in a run, select its first path and
latest measured native attempt. Missing samples never become zero. Accepted
advisory findings also persist in the existing runs.findings column so scoped
metadata reads need no workflow body. TestCPUHistoryUsesFiveFinishedRepositoryStepSamples
and TestCPUAdvisoryPersistsWithoutLoadingAdmission guard those reads and writes.

### Schema 25 hold expiry causes

Schema 25 adds `native deadline`, `notice window`, `assist window` and `4h hold cap`
to the persisted assistance-cycle causes. The single 24-to-25 step rebuilds only
`assist_cycles` in the migration transaction, retaining every column and row,
its run foreign key, unique generation/open-node indexes and terminal-row trigger.
Fresh databases apply the same definition; schemas 22, 23 and 24 retain their frozen
layouts. `TestHoldExpiryCauseMigration`, `TestHoldExpiryCauseMigrationRollback`,
`TestMigratedAssistanceConstraints` and `TestHoldRecordExpiryReasonsRealStore` pin
upgrade/reopen durability, rollback, constraints, end events and reason statistics.

### Schema 29 event advice

The 28-to-29 migration removes obsolete string `next_command` advice from event
envelopes and string `first_command` advice from `run.held` and `run.hold_ended`
payloads. Releases v0.30.61 through v0.30.65 wrote string advice on `run.held`;
v0.30.62 and v0.30.63 also wrote an empty `first_command` on `run.hold_ended`.
That empty string caused the hold-statistics decode failure; v0.30.64 and
v0.30.65 omitted it. The migration preserves object advice, authored data, hold
evidence, event IDs and audit records. The numbered migration and schema advance commit together;
readers accept only the current advice shape. Hold statistics report undecodable
records as format failures, reserving integrity and recovery advice for database
integrity failures. Every stored-record decode failure names its record kind. `TestEventAdviceMigrationPreservesFacts`,
`TestEventAdviceMigrationRollsBack`, `TestAssistStatsPreviousReleaseHoldEnd` and
`TestAssistStatsDecodeFailureIsNotIntegrityFailure` guard these facts.

### Schema 30 Task counts

Schemas 26 to 29 kept per-owner Task counts for the owned `events_wait` standing
watch in `observation_owners`, with insert, delete and owner-change triggers and two
owner expiry indexes. The 29-to-30 migration drops them and removes the session
reference from retained Task values in the transaction that advances the schema;
every Task row, state and result remain. Admission counts the owner's unexpired Tasks
directly. `TestObservationAccountingRemovalSchema30Upgrade` and
`TestObservationAccountingRemovalSchema30Rollback` pin upgrade, reopen and rollback
on the frozen schema 29 fixture.
