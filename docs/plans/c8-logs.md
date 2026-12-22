# C8 — Logs

## Purpose

C8 retains bounded native container output, reads exact run/container spans, and
supplies bounded filtering and evidence removal. It does not observe Workflow
status, compute a step plan, classify execution failures, schedule work, authorize
actors, fetch credentials, publish results, or decide retention eligibility. Live reads use requested
Kubernetes `pods/log` streams; completed containers get one stored copy. Missing or
incomplete output has a reason. C8 takes purge and plan facts from its caller.

## Owned data and public contract

The [Shared contracts](README.md#shared-contracts) are normative for shared admission,
plan, step/attempt/count, failure/retry, actor, source, Git, event, identity and
runtime-configuration types. Local descriptions below specify component behavior and use
those definitions; they do not define rival DTOs.

- `Store` owns `<run_id>.log` and its native container index under the configured log
  root. `ContainerLog` binds `node_id`, `pod_uid`, `pod_name`, `namespace` and
  `container_name` to an immutable half-open `[start,end)` span, reason, detail and state (waiting/following/copying/captured/interrupted).
  Streams and verified provisional-parent attribution are process-only inputs. An empty captured container has an exact empty span; it differs from an
  uncaptured container. **Delta:** remove the `burn` field and historical marker-range
  index variant. Internal byte ranges carry offsets, not a second step hierarchy. The synced index retains exact server-only infrastructure receipts and successful-delivery tombstones. Every missed write, including a success with no older failure, is retained for reconciliation under the existing 1024-process/64-run receipt bounds. Overflow makes the affected run uncertain; exhausting the 4096-run uncertainty bound refuses all handoffs rather than forgetting uncertainty. Source/secret callbacks register a durable pending count before work; if the log volume refuses registration, C7 must durably mark completion unknown before delivery continues. The last callback reconciles all results and syncs the cleared count; failed reconciliation retains uncertainty. Process drain and full receipt reconciliation must match before handoff. Restart cannot prove drain from an empty process map. Pre-protocol indexes retain an explicit completion-unknown marker on any later write; a new generation cannot erase legacy delivery uncertainty. Handoff syncs body/index/directory and transfers the native archive generation to C7 before finalizer release. A complete snapshot is bounded to 2048 records and 1 MiB plus 2 KiB metadata; invalid, missing or oversized evidence refuses without truncation. SQL owns infrastructure after atomic transfer, including while files are partly absent. Every writer admission clears the prior handoff in C7 outside the gate; bounded generation admission avoids per-line SQL. Target seals cover all admissions and commits; other targets continue while SQL waits. Read routing rechecks seal transitions and consults the durable fence before using an index. Completion seals preserve stable reads; transfer seals refuse new reads until SQL routing is authoritative. Startup binds that rule before native recovery or delivery. C7 owns the only durable purge fence. Every transfer lookup releases the shared preparation slot; an unknown outcome retains one bounded snapshot on its target seal. A later same-target operator request reconciles that snapshot before receipt shortcuts, retires confirmed receipt or absence, and cannot retire an in-flight begin. Source registration also retains the verified run/Workflow/node/path/Pod/restart identity and a callback token, bounded to 1024 per run and process flight. A fresh source success atomically syncs its receipt and settles its own token plus matching interrupted or joined source callbacks; another live callback, another identity, failed or unregistered delivery, and anonymous pending work stay fenced. A synced success survives process death before callback join; live callbacks still fence archive handoff.
- Keep the narrow tracking, reserve, release-before-open, commit, list, filtered read
  and stored-stream operations. C5 verifies native ownership and opens the source; C3
  wires it. C8 accepts bounded bytes and verified identities, never a caller-selected
  filesystem path or an inferred Pod name.
- C4's immutable YAML plan supplies logical steps from admission. C2/C5 associate native
  attempts and container bindings with those entries; C8 does not discover steps from
  text or derive another plan. One UI log part belongs to each planned step; attempts
  retain selectable `node_id`/container identity. Repeated display names never merge
  output.
- `Filter` carries pattern, surrounding context, line offset/limit, tail and optional
  absolute byte offset, under the caller's context. Head cursors move forward; tail
  cursors move backward. Preserve `Meta`'s snake_case fields: `scan_limit_bytes`, `total_lines`, `matched_lines`, `returned_lines`, `tail`, `truncated`,
  `bytes`, `line_numbers`, `line_offsets`, `scan_complete`, `bytes_exact`,
  `scanned_bytes`, `withheld_bytes`, `withheld_lines`,
  `omitted_long_lines`, `has_more`, `next_byte_offset`, `follow`, `copying`, `waiting`, `reason`, `detail`. Counts over an incomplete scan
  cannot claim whole-log totals. `waiting` marks planned output with no capture yet; it never marks interrupted or captured output. `run_logs.pattern`,
  `run_logs.raw` and CLI `--raw` use plain content; remove automatic prefix stripping.
- C1/C2 own authenticated surfaces: MCP `run_logs`, selecting id or sha with optional repo,
  container inventory via `containers:true`, exact `node_id`/`container` selection, and
  the whole-run `raw` view. Responses retain `run_id`, `output`, window/bounds metadata
  and native selectors; inventories are `{run_id,containers:[..]}` with `node_id`,
  `step`, `pod_name`, `container`, `stored`, `reason`. `step` selects the admitted
  Workflow-relative path, without the Workflow prefix or retry suffix; `node_id` selects
  a native attempt. Remove `burn`, `available_pairs` and CLI `--burn`; no aliases. An
  omitted step uses the recorded failure; ambiguous names refuse with candidates. Strict
  decoding and typed forwarding belong to C1/C2; remove raw-map forwarding.
- Keep `GET /api/runs/{run}/logs`, `/containers`, `/containerlog` and
  `/containerlog/stream`. The last streams plain text, not SSE, with explicit native
  selectors and optional `follow`. `oberth log` exposes container listing and
  node/container selection. Unfiltered MCP `run_logs` and CLI reads default to the last
  200 lines and explain the window. Failed/held-step tails without pattern/offset/cursor also stream earlier selected spans into detail under `Earlier failure lines:`: whole `--- FAIL:`, `FAIL<TAB>`, `panic:`, `FAILED `, `Error:` and `error:` lines, in order, excluding exact tail duplicates; at most 40 lines/4 KiB including header and `N more failure lines omitted.`. Keep the first fitting lines; count oversized lines without cutting them. Tail bytes, offsets and provenance remain unchanged. The additional pass is linear with bounded memory; its actual reads and selection-sized allowance are included in scanned_bytes/scan_limit_bytes, separately from the ordinary 4 MiB window. Live previews summarize only their existing bounded snapshot. Explicit pattern/limit/tail/ offset/byte-offset
  values suppress that default; null means absent. Direct HTTP and SHA-selected
  logs retain their defaults. C2 maps typed public read states to transport responses
  and supplies purge actor/date. ReadRequest carries Selector, Filter, PlannedSteps
  and Purged; the latter two come from the immutable plan and service purge record.
  C8 stores neither and writes no purge tombstone. Follow is a fact offered to the
  view, independent of the reason; reading retained bytes does not start a live stream.

**Delta:** The public read states are derived from caller facts and capture receipts:

| State | Result and reason |
| --- | --- |
| No body yet | successful empty read, scan_complete=true; `run has produced no output yet` |
| Planned step without native binding | InvalidTransition; `step waiting to start` |
| Running step | InvalidTransition; `step is running`, Follow=true, even on the error |
| Reserved/copying output | InvalidTransition; `step output is being copied` |
| Caller says purged | InvalidTransition; `log was purged` |
| Step outside supplied plan | NotFound; `step is unknown` |

A known step with no matching node/container says `no log matches this selector`;
an interrupted copy says `container capture incomplete`. Retained attempts remain
readable while another waits. Mixed capture reasons become `container output incomplete`
with Truncated=true and all detail preserved. These reasons never promise a stream.

## Allowed dependencies

C8 uses the standard library and `internal/publicerr` for public failures, as listed in
[dependencies.json](dependencies.json). Callers supply contexts, byte streams,
scalar identities and limits. C1 consumes filter types; C2 authorizes explicit purge; C7 supplies finished retention candidates;
C3/C11 compose; C5 verifies native bindings before opening log streams.

## Invariants and budgets

1. Physical identity is run + Pod UID + container; native node attribution can refine
   only from a verified parent boundary. Namespace/Pod-name changes or unrelated
   children cannot reuse a receipt. Refined attribution preserves span, reason and
   capture state. Following availability requires a current verified observation; missing sources, retired observers and process restart end it without changing captured spans or active copies.
2. Reserve durably before opening a source. Ordinary captured or interrupted attempted copies are
   never reread after restart. Final-container archives may retry only unpublished copies; published spans never reopen, including after restart. New archive commit requires a complete bounded source read. Cleanup accepts any captured terminal receipt, preserving its explicit gap or interruption. Missing terminal sources gain one durable PodMissing or never-ran receipt; failed archive storage still blocks deletion. Only a reservation whose source never opened may be
   released on cancellation. Stream to an unlinked bounded spool outside append locks;
   serialize only the file/index commit. Sync bytes before publishing their span; index
   replacement is atomic. Reject invalid or unavailable ranges. Slow logs cannot block
   native status, identity delivery or retirement.
3. One positive aggregate run-log cap includes container copies and ordinary run output:
   default 64 MiB, configured by `--run-log-limit-bytes` / `retention.logs.limitBytes`.
   Preserve a reason even when the remaining byte budget cannot hold its text. C5's copy
   observation shares 30 seconds; readers close on cancellation. Capture failure,
   missing Pods or truncation never manufacture an exit code or rewrite a native
   verdict. No background log follower, reconnect/resume cursor or final-drain protocol.
4. Filtered reads return at most 4 MiB and scan at most 4 MiB, including actual
   read-ahead and repeated tail windows. Regex is at most 512 bytes; context is 0–50
   lines; offsets/limits are nonnegative. Omit records over 64 KiB explicitly; preserve
   complete records and valid UTF-8 boundaries. Cursors progress even across giant
   records or absent matches. Report partial work honestly. **Delta:** delete the
   historical 8 MiB discovery-plus-filter allowance and active marker index; native
   bindings need no text discovery. The one MCP `run_logs` tool uses this scan
   bound. Retain the 8 MiB index-decode bound.
5. C2's interactive read budget is ten seconds, including waits. Pattern scans allow one
   per authenticated credential and two globally, acquired in that order; internal
   failure excerpts do not wait for those slots. carry contexts through scanning,
   index-lock waits and reservation/commit reads. C1 allows four native HTTP streams per identity outside
   a shared max(256,64+N) pool (N=1..100), capped at 64 per identity. It checks access each second, with a
   30-second reauthentication interval and five-second checks, bounds writes to 30 seconds and joins work on
   cancellation. These protect server resources; they are not run capacity gates.
6. Log bytes confer no status, identity, grants or retry authority. Preserve plain
   output even when it resembles an old marker. The in-Pod credential wrapper does
   not mask output; the server never receives credential values and does not
   promise to mask workflow text.
7. Confine evidence to the log root, validate run IDs, require regular files, and refuse
   symlink evidence during purge. `Usage` counts one archive; `Inventory` counts the root. `Purge`
   removes only the versioned receipt's owned regular body/index names and returns bounded progress and errors. It removes the body before the index so the index proof survives the first unlink. It checks surviving identities and index digest before deletion and at each unlink, releases the gate between steps, and syncs the directory even when replay finds both names absent. No database operation holds the log gate. Unknown, replaced or legacy evidence refuses removal. Preexisting readers retain their descriptors and allocated-byte charge until close; successful name removal grants no physical reclamation credit. Full body/index purge requires an affirmative durable archive handoff and complete receipt transfer; unknown completion refuses before intent. C8 cannot decide eligibility. Retention keeps immutable
   run/step/audit facts. do not retain obsolete sidecar names or delete C7's YAML plan.

The human CLI view puts each selected step's own output under its step heading.
Authored exit evidence selects own output. Otherwise the latest diagnosis hint for
the selected failed attempt chooses its source. Executor containers appear only
when a step failed outside its own container, such as during source delivery.
Explicit node/container selection remains available; no extra flag is needed.

With no explicit step, `oberth log <run>` selects the failed step, then the running one,
and follows it as output becomes available. C2 and C11 preserve that selection for live
and retained reads. Generated reasons are at most 40 characters; remedies at most 120;
complete native text stays in detail.

## Inspections

The requirement sentence is the inspection contract. These inspections are planned.

| Requirement | Inspection |
| --- | --- |
| [REQ-C8-001](REQUIREMENTS.md#req-c8-001) | `live-logs` (walk_step) |
| [REQ-C8-002](REQUIREMENTS.md#req-c8-002) | `live-logs` (walk_step) |

**Delta:** `live-logs` begins before a step starts, explains pending state and follows
the running step without another observation; `retained-logs` repeats the no-step
selection after completion. `TestNativeCaptureContract` covers reservation, interrupted
capture, restart, empty spans, caps and atomic index publication. `TestLogScanContract`
uses an independent byte-range oracle for UTF-8, giant lines, both cursor directions and
cancellation. `TestLogReasonCatalog` checks every reason/remedy and preserves
full detail. `TestPurgeUsesDurableReceiptAndNeverReopens`,
`TestPlannedStepsWithoutPodsAreWaiting`,
`TestRunningReadOffersFollowWithoutPromisingStream` and
`TestUnmatchedContainerDoesNotMakePlannedStepUnknown` check the caller-fact boundary.
`TestMixedCaptureReasonsCollapseWithoutLosingDetails` checks mixed diagnostics.

## Retired terms

Text markers → native attempt/container identities; marker indexes → exact byte spans;
stream-resume journals → once-only capture receipts.

Live held-step fixes and authored reruns keep the same run, Pod and log attribution across
hold generations. No successor span or rerunning-on-F marker bounds live assistance.
Terminal retry retains carried-step log ancestry. Patch bodies and secret match excerpts
never enter logs, events or notices. Never print secrets or the environment during assistance.
C1's equal-privilege run_patch supplies the combined patch at the last hold; ordinary log
access grants no patch access. Collection/restart may remove bytes while metadata remains.

## Copy completion

`Meta.Copying` is true while any selected receipt has an active copy, including
when older attempts already have readable bytes. Views may poll until that copy
commits or is interrupted; reading never opens a source. This fact is independent
of live `Follow` and the run or step execution status.

Default own-output reads trust the native projector's authored-container role.
Container-set membership comes from the native template, including a member named
`main`; sidecars and executor containers do not acquire that role from their names.

Read-only usage separates body/index logical and allocated bytes, capture loss from window truncation, physical resume sources, current protection and pending/completed purge receipts. Legacy purge time and archive eligibility remain unknown; preview grants no purge permission. Run get/log views carry only the authorized run's usage. Admin version adds a paged, non-atomic installation inventory with staging, unknown/nonregular entries, root allocation, owner-tracked unlinked spools/reservations and open reader inodes (charged once until the last close) and actual filesystem free bytes/inodes. Durable protection is reported separately from unknown archive eligibility. DB/WAL/Git/other state has a separate 4 GiB advisory budget; metadata-only traversal is bounded, follows no links, excludes the log root and withholds headroom on unknown allocation. Inventory takes no append gate; unknown accounting withholds budget headroom. The single positive logs.retention_budget_bytes defaults to 2 GiB of eligible logical body bytes. All bodies, including protected archives, apply trim pressure; permanent indexes remain outside the body budget. C7 supplies terminal handed-off runs outside durable-work fences, unprotected first and then proof-protected, oldest finish first with sequence as the tie-breaker; C8 seals and validates original identities before evicting bodies. A synced zero-byte trim marker precedes unlink, survives restart and fences later writers; immutable index bytes, spans and delivery facts remain. Reads and run views report log trimmed, independently of capture-cap truncation. The existing maintenance loop enforces the budget single-flight after readiness, successful archive handoff and hourly ticks. One pass after readiness runs in the background without delaying or failing startup. Each successful CompleteArchive sends a non-blocking signal on a one-slot channel; bursts collapse into one pending pass. No new worker or queue exists; writers perform no retention scans and never wait for retention. A failed candidate stays intact, increments the process-lifetime log trims refused counter and does not block later candidates; failures belong to log retention health and never refuse startup or writers. Already trimmed bodies with nothing pending skip ownership lookup; enforcement stops when under budget, after replaying outstanding trim intents. Transfer receipts and completion-unknown state clear pending classification while preserving the marker and protected body. Running, collecting, uncertain or transferred archives remain intact; their bytes and permanent indexes can exceed the budget, reported as excess. Open reader inodes and capture spools stay separately charged until close. System status reports retained bytes and durable marker count, including after explicit purge, and warns when total retained bytes reach 80% of the body budget. The existing writer fence refuses trimmed promotion/resume dependencies with log body trimmed by retention budget. Install and upgrade accept --logs-budget-bytes; omission preserves the saved choice. Installer requires staged-source worst case + log budget + a fixed 2 GiB state/evidence reserve + a fixed 2 GiB spools/mirrors/scratch reserve within storage.size; the state reserve leaves room for future G4 timing receipts but implements none. Upgrades must expand an existing PVC first or lower the budgets. These fixed planning reserves do not impose aggregate quotas; mirror growth, concurrent scratch and local backup staging can still need more headroom. TestLogRetentionCandidatesFinishOrderAndActiveFence (including missing finish times), TestRetentionSkipsRefusedCandidateAndStopsUnderBudget, TestRetentionWritersNeverSeeRetentionErrors, TestRetentionWritersLeavePreparationSlotForOtherHandoffs, TestRetentionSingleFlight, TestRetentionPendingTrimClearsWhenProtected, TestLogRetentionAfterReadinessDoesNotDelayStartup, TestLogRetentionAfterArchiveCompletionWithoutTick, TestArchiveCompletionSignalsCollapseWithoutBlocking, TestLogRetentionFailuresUseLogHealth, TestDefaultLogRetentionReviewUsesIntegerBytes (fixed default Review rows fit 80 columns), TestRetentionPreservesIndexAndPurgeAfterTrim, TestRetentionRecoversMarkerBeforeUnlink, TestRetentionNeverEvictsUnsettledOrBusyLogs, TestLogRetentionBudgetRefusalAndReview, TestStatusReportsRetainedLogBytesAndEvictions, TestRetentionProtectedGrowthKeepsNewPassesPromotable, TestRetentionBodyBudgetTrimsOldestWithPromotionReason, TestStatusWarnsAtEightyPercentRetainedLogs, TestInstallAndUpgradeLogBudgetFlagReachesReview and TestUpgradeKeepsLogBudgetUnlessFlagSupplied decide these rules.

### Assisted step output

Before explicit held-step dispatch, C5 checkpoints the stopped command's cumulative native log and a server-rendered banner. C7 supplies the exact recorded cycle and at most 65 matching audit rows; the public banner shows each exec's argument count, audit row ID and exit result. The exact argv SHA-256 remains only in the audit. A banner has at most 16 exec entries, a patch count/digest summary, the recorded failure exit and an optional labelled 200-character operator note visible to all repository readers. C8 bounds it to 4 KiB and charges it to the same body cap; archive protection governs retention. Verified native terminal exits and recorded preceding-generation exits are appended by C8, outside the helper completion path. A synced source-byte cursor and per-container continuation spans preserve the original prefix, each banner and rerun output without reopening a completed receipt accidentally. The explicit checkpoint makes the resumed source following again; final capture appends only the cumulative source suffix. No worker, timer or dispatch retry is added. Only server-written index ranges produce assist_lines in filtered windows; pod text never creates trusted marks. C11 renders those marked banner lines with the existing wrench. Native live following skips the already retained source prefix, preserving the indexed banner. A failed checkpoint refuses dispatch; a repeated cycle checkpoint is idempotent. TestAssistLogOrderAndIndex, TestAssistResumeRetainsBeforeDispatch, TestAssistLogFailurePreventsDispatch, TestAssistHelperRerunOutputAndFinalExit, TestAssistBannerUsesRecordedAudit and TestAssistLogSharesRetentionCap decide these rules.

Promotion proof (both source and tested result) stays preferred while its delivered result heads the protected branch and for seven days after replacement, covering a weekly investigation cycle. A passed unassisted live branch-head proof not yet promoted gets a 24-hour review day. Existing publication receipts, receive heads and the store clock supply the rule; no timer or worker is added. Proof priority yields only after unprotected bodies, oldest finish first in both groups. Durable archive and work fences remain mandatory. Usage reports these priorities in protection_reason; status warns of protected proof eviction and names logs.retention_budget_bytes, using the existing durable trim fence across restart. TestPromotedProofRetentionAfterDelivery, TestProofReviewRetentionWindow, TestProofReviewRequiresLiveUnassistedHead and TestProofRetentionOrderAndBudgetSacrifice decide these rules.
