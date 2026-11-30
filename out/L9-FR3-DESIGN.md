# Repeated held-step assistance and one final patch — r3

Baseline: reviewed main at `4f429d596b7e70209bf00cbbbb43ab27b40de9be`. Incorporates RV1 M1–M6 and m1–m10 plus the binding coordinator decisions.
S1 was reviewed at `00de7461` (tree `d3eb67ef`); its RV1 fix round is complete at `27e93def667aebebd75cc6b8ec1bd429a3170340` on `l9/fr3-s1`, report READY. S2 includes the RV2 N1 document correction.
The feature gate stays OFF through S1–S5. Existing C5 reviews and the real walks decide S6 activation.
Bytes may live in server MEMORY; that is not persistence. Only cycle metadata reaches durable history. Patch reads reuse existing hold-exec privilege.

## 1. Current behaviour against A–E

Baseline references below are to `4f429d5`. Named tests prove unit/contract behaviour, not a real deployment walk; the S1 additions are recorded separately below.

| Goal | What exists and its proof | Gaps |
| --- | --- | --- |
| A: repeated fixes in one run | `internal/argojob/helper_start.go:122` holds a failed final attempt; `internal/argojob/hold_exec.go:82` permits arbitrary inspection commands. `TestBInspectionSurface`, `TestBActionAdmissionAndClose`, `TestHoldSelectionIsLiveAndUnambiguous` prove command freedom, close rules and selection. | `internal/admissioncontract/plan.go:5` disables assist. `internal/app/resume.go:27,73` requires pushed F and accepts a successor R2. `TestResumeAcceptsBeforeNativeEffectAndKeepsR1Immutable` proves that different identity. `TestInPodResumeDormantGate` proves dormancy. `helper_owner.go:191` and `helper_rerun.go:326` allow one rerun and return its failure instead of holding again (`TestHoldRerunOneShot`, `TestHoldRerunReturnsAuthoredExit`). No repeated same-run resume. Private per-step source copies also need an ordered overlay for later steps. `TestBSerialHoldsAccumulate` measures two separate helper lifetimes, not repeated fixes in one run. |
| B: count, steps, actor | `internal/model/history.go:28` has a monotonic boolean. `internal/store/hold_actions.go:10` audits actor, step, native identity and argument digest before dispatch. `TestMovingStateContract/inspection`, `TestHoldAuditPrecedesNativeEffects`, `TestHoldAuditFailureHasNoNativeEffect` prove attribution and atomicity. | S1 now supplies cycle records, exact count and transactional closure; S2 still must wire native generations and S4 must expose the count. Several execs may share one cycle. Failed dispatch counts; refused preflight does not (`TestRefusedInspectionDoesNotMarkRun`). |
| C: combined patch | Source has exact admitted bindings; current in-Pod resume installs F's complete checkout, deletions and modes, retaining untracked state (`TestRerunCheckoutIsF`, `TestRerunReplacesTrackedKeepsUntracked`). | This transfers pushed source into the Pod; it exports no assistance edits. There is no patch receipt, accumulator, read tool, sanitization or retention policy. Each Pod has a private tree (`docs/pipelines.md`, Source section); an end-only diff loses prior Pod changes. Current flow commits before every resume, contrary to one final agent commit. |
| D: fresh evidence | `internal/model/history.go:144` excludes Assisted/resumed origins. `TestMovingStateContract/inspection_evidence`, `TestArmedFinishMarkCommitsWithVerdict`, `TestResumeNeverEvidence`, `TestAssistedRunNeverPlainPassed` prove exclusion and display. `TestPassedResumeRerunsAsOrdinary` proves an explicitly requested fresh run is ordinary. `TestPushOptionsAreExact` proves `oberth.run` and `oberth.assist` are separate options. | Preserve these predicates for same-ID cycles and patch-derived source; never infer evidence from a count of zero. Prove the final patch commit starts an independent full run, carries no overlay, and can promote only after passing. No existing test proves that complete patch-to-promotion walk. |
| E: restart, abandon, failure, secrets | The helper outlives the server; live discovery uses exact native identity (`internal/argojob/hold.go`). `TestServiceRestartObservesSameDurableRunWithoutStarting`, `TestTaskResultSurvivesDatabaseReopen` prove durable observation, not full hold survival. `TestHoldReleaseAuditsExactIdentity`, `TestReleaseStopsExecBeforeReplyCompletes`, `TestBExecAdmissionBarriers` prove release ordering. `TestBUnexpectedWrapperRestart` refuses accidental helper replay. `TestBAllResolvedSecretRoutes`, `TestInspectedStateNeverReachesSecretStep`, `TestInPodAncestryNeverReachesSecretRetry` guard declared/resolved routes and later steps. | No live server-restart hold walk or durable cycle outcome. A failed rerun exits instead of reholding; a failed exec's private cause is not cycle history. Repeated holds have no generation in notice dedupe (`internal/service/observation_holds.go:22`). Release is cooperative, not a guarantee of native finalization or detached-process cleanup. Image/fetched/shared secrets are explicitly outside current certification; raw exec streams are returned, not secret-scrubbed. |

Push/admission already gate assist through one constant (`internal/app/admit.go:55`, `push.go:253`).
`internal/app/assist_notices.go:21` groups complete refusals within 80 characters; `TestRefusalReasonsAreUniqueBoundedAcrossRuns` and `TestInvocationRefusalsStayCompleteAndUnique` cover it.
`internal/gitcache/push_options.go:13` accepts `oberth.assist=1|0` independently of `oberth.run=1|0`; requesting assist alone is not an intervention or evidence taint.
`run_hold_exec`, `run_resume`, `run_hold_abandon`, `run_wait` in `internal/apicontract/tools_runs.go:14` and `action_args.go` currently expose inspection, pushed-fix successor resume, release and observation; none reads a patch.
The current guidance in `docs/agents.md`, `docs/security.md`, `agent/skills/oberth/SKILL.md` and `internal/api/skills/oberth-ci/references/fix-resume.md` requires a fresh unassisted pass.
Plan owners C1/C2/C3/C4/C5/C6/C7/C8/C9/C11 describe that successor flow, source handoff, log spans, evidence and dormant enablement; they must change together before the API changes ship.
C5 also has open Pod-replacement/restart evidence and direct-native-retry review conditions plus the real activation walk. This design does not waive them.

## 2. Smallest design

### One run, attempted interventions and the close rule

Keep one run R, tested commit C, native identity, admission and original branch through all live-held fixes.
A cycle starts at the first admitted exec in a native hold generation, or at explicit resume with no preceding exec. Audit, insert and Assisted commit before dispatch; refused preflight counts nothing.
`assist_count` is COUNT(rows), always exact. N counts attempted interventions, including an unknown dispatch that changed nothing; it does not count successful fixes. Several execs in one generation share one cycle.
The opener remains the cycle actor; every later caller remains attributed in digest-only command audits. Store sequence, step, actor, native/node/Pod identity, generation, times, outcome, fixed cause, exit and digests.
A failed inspection keeps the hold and its fixed cause/exit. A failed authored rerun reholds at a higher generation, permitting another cycle in the same R and Pod.
In the writer transaction, a higher-generation open or observation closes every lower open generation of that node before proceeding. Terminal node results, abandon, expiry, cancel and Pod loss close the applicable open generations too.
Use the helper's exact generation-bound result when available; otherwise record `unknown` or `lost`. Closed outcomes and their metadata never change. A lost reply therefore cannot block g+1 behind an old open row.
Outcomes are `open|passed|failed|abandoned|expired|canceled|lost|unknown`; cause is a fixed-code enum, never argv, stderr or path text. `TestAssistCycleClosesOnHigherGeneration` guards this rule.
Keep Assisted/HasAssistance as the evidence predicate even with count 0. `TestZeroCycleAssistedNeverEvidence` covers armed failure, CI/publication/promotion refusal and `assisted; not evidence` without `×0`.

S2 replaces the dormant live-hold pushed-F resume with `run_resume {id,step,hold_generation}`, returning the same R and cycle sequence; a commit argument on a live hold refuses.
Keep the useful terminal-failure `{id,commit}` retry and its successor semantics. There is no fallback or compatibility mode.
Protocol 3 loops hold/rerun/hold, reusing saved argv, cwd, environment and streams. Keep frozen eligibility, consumed-result and remaining-secret-route restrictions. Remove the dormant live-hold successor/relabel/F-snapshot path in S2 with the contract/help swap.
The helper's server-origin peer check, exact native binding and close mutex fence exec, collection, resume and abandon. Only the explicit actor request runs the authored command.
An uncertain dispatch is observed by its exact generation/operation before another request; restart never redispatches commands or creates a Workflow. S2 owns restart, abandon and close-observation reconciliation.
Hold generation enters frames, notices, native/event dedupe and wait continuation, so repeated holds in the same Pod are observable.
The original absolute hold expiry includes rerun time and bounds N; fixes/restarts never renew it or native deadlines. Expiry says `hold expired`; the three-fix walk must provision enough TTL.
Abandon stops registered inspection groups without rerunning; native teardown removes the workspace. Detached processes and native collection have no helper-TTL cleanup guarantee.

### S1 implemented: one next-free schema 9 migration (8→9)

S1 freezes baseline 8 and adds only this empty table, index and terminal-row trigger; no runs columns or existing records change. Every existing run has exact count 0; there is no legacy/exactness/null-count machinery.
The reviewed/fixed storage definition is `internal/store/schema9.go` at `27e93def`: one empty metadata table, sequence/identity/open-node constraints and immutable terminal rows. Cause codes add information beyond outcome/state; run finish/cancel clear cause and exit.

Sequence allocation, generation closure, actor attribution, metadata checkpoints, monotonic Assisted, audit and events share the existing immediate writer transaction.
Patch metadata belongs to a cycle. S1 currently projects by seq; S3 changes the current-patch view to the sealed before_digest/after_digest chain head: its after_digest is not another sealed fold's before_digest. Require a verified head, otherwise refuse. The head's seq is a label only; patch_digest identifies the bytes, including after out-of-order sibling release.
`patch_state` is `none|sealed|blocked`; missing bytes are an availability refusal and never rewrite an immutable terminal checkpoint.
S1 also updated chart schema, layout/provenance guards, the frozen schema-8 preservation fixture, backup/restore and the shared store/fake cycle contract. No native generation wiring or public tool was added.
Implemented deciding tests: shared `TestMovingStateContract/assist_cycles/count_and_actors`, `TestAssistCycleAuditRollback`, `TestSchema8To9AssistPreservesHistory`, `TestAssistCycleBackupRestore`, `TestAssistCycleClosesOnHigherGeneration`, `TestZeroCycleAssistedNeverEvidence`.
All 30 S1 fix-round removal controls failed their named tests and were restored; focused race, vet, guards, parity and pinned lint passed. Recipes are in the S1 report; no mutation harness remains in the repository. History decoding is on the Run read path only, and a no-op observe writes nothing.

### One hold-entry snapshot, one server-memory overlay

At hold entry, take ONE stat-filtered hash snapshot of the main source root: path → size, executable bit, SHA-256. Do not resnapshot the tree after each exec.
At release, or on an authorized read, collect only paths changed since that snapshot, including additions/deletions. Unchanged build-generated files never become fixes.
For a changed path, its entry preimage must equal delivered C+overlay. Dirty pre-hold overlap refuses; it must not sweep prior build writes into the patch.
The server folds accepted changed paths into ONE in-memory map: path → bytes/executable bit, or deleted. Later accepted changes win; an entry equal to C drops out. No replay log or per-cycle byte copies.
Independent sibling holds are allowed. Serialize folds in explicit release order, independent of cycle sequence, without a queue or an earlier-cycle refusal. Record each fold's before/after digest so S1's existing chain identifies the current patch. Compare each changed path's delivered preimage with the latest map too; a same-path conflict keeps the second hold.
A preview composes the selected held cycle with committed map state; it neither releases the hold nor writes SQL/changes run state. Release prepares the map, commits metadata and publishes memory under the per-run gate; a crash between those steps requires verified reconstruction or refusal, not a fictitious crash-atomic memory store.
Later main-source consumers receive C+map through existing source delivery. Record delivered cycle seq/digest and the overlay path/digest manifest; pins and ordinary fresh-run locators never receive it.
No extra run helper, shared accumulator volume, cross-Pod acknowledgement barrier or advertised helper-retention promise is introduced. The server already needs these bytes for reads and the secret check.
After server restart, rebuild from the newest LIVE HELD Pod that received the overlay, using its delivered manifest, files and hold-entry snapshot. Verify C, native identity, delivered version, paths and digests before publishing the reconstructed map.
If there is no such Pod or the manifest/files do not prove the required version, fail closed, including source delivery to the next consumer. Reason `assist source unavailable`; remedy `Push your reviewed patch for a fresh run.` No replay, guessed empty overlay or disk/backup recovery.
An actor can read current edits while held, including the intended LAST hold before final resume. Preserve that local patch copy; the final run's patch_digest confirms it is the final combined patch.
Terminal reads may use server memory until run collection or server restart. After either, absence is a bounded refusal; do not promise post-terminal reconstruction without a live held Pod.
Generate ONE Git-compatible unified diff C→C+map on the SERVER from retained C blobs and the composed map. Use a bounded in-memory diff; never execute Git on the step's mutable .git or write overlay blobs to gitcache/disk spool.
The agent applies/verifies the patch at C, shows the complete patch to the person before committing, makes ONE F commit and pushes `-o oberth.run=1` with assist omitted/false.
The new full run RF has no overlay, cycles or resumed origin. Only its ordinary exact-commit pass can promote. Oberth never commits, schedules, queues or retries this loop on its own.

Compare ONLY the executable bit with C's Git mode; read-only delivery permissions 0444/0555 must not create false mode changes when files are replaced as 0644/0755.
Use text additions/deletions and executable-bit changes; rename is delete+add. Reject changed binary/NUL/non-UTF-8 files, symlinks, submodules and special files. Binary remedy: revert the binary change before release.
Bounds: 256 changed paths, 1 MiB per candidate text file, 4 MiB total changed bytes and 4 MiB full patch, 30-second collection, existing 100,000-entry source inventory plus 256 new candidates. Refuse excess; never truncate a complete patch.
Use C's ignore rules for new files; changed ignore files grant no new collection authority. Exclude .git, .oberth/**, declared outputs/artifacts, caches and pins. .oberth changes refuse specifically: `patch includes .oberth files`.
No credential/profile/.env/private-key filename heuristics or read-side no-follow/hardlink/root-swap race machinery is added. Ordinary .env.example edits are allowed; keep link/special-file refusal and bounded source traversal for format/source integrity.
Dynamic output/cache paths that cannot be separated from source refuse export. Exclusions apply on both sides of renames; excluded content, raw stderr or partial hunks never enter refusal messages.

### Read surface, messages and existing displays

Add read-only `run_patch {id,step?,sha256?,byte_offset?,max_bytes?}` / `oberth run patch <id>` / GET `/api/runs/{run}/patch`.
Return `{base_commit,sha256,version,files,bytes,complete,available,patch,next_byte_offset}`; select one current held cycle when several exist. A held preview is confirmed by the final recorded digest, not treated as evidence.
Pages are at most 64 KiB and bound to the complete patch digest. Collect the current candidate and check the entire ≤4 MiB buffer before the first page; never mix snapshots or scan pages independently.
`run_get` adds exact `assist_count`, ordered `assist_steps`, paged `assist_cycles`, `next_assist_after` and digest/size/state metadata. Cycle reads default to 50, maximum 200; rows contain actor/outcome/fixed cause, never argv/raw streams.
`run_list`/`run_wait` show count/steps/availability, not bodies. Ordinary readers get no file list or patch bytes; the patch read uses the authority in section 3.
CLI summary `assisted ×3 · build, test` and per-cycle actor detail use the existing detail area; wrap complete long step lists outside the reason cell.
The browser uses its EXISTING reason/detail line for the same count/steps/actor detail, with no new row label, status or colour. Zero-cycle Assisted says `assisted; not evidence`, never `×0`.
Help and guidance say N means attempted interventions, including no-exec resume and unknown dispatch. A failed fix says `fix command failed`; expiry says `hold expired`.
Central fixtures enforce reason ≤40, refusal ≤80, remedy ≤120, complete and without ellipses. Example refusal: `Patch export is unavailable for this run.`; remedy: `Push your reviewed patch for a fresh run.`

## 3. Security: equal privilege, actor and channel separation

Guarantee: only an actor already permitted to run_hold_exec on this run reads its patch. It adds no disclosure beyond what that actor can already read/print through exec, during live-hold or server-memory availability.
Reuse hold-exec scope/revocation, frozen eligibility and exact native/run binding before EACH page; ordinary run_get authority, a notice, cached authorization or a download URL grants no patch access.
Declared/resolved secret-route steps stay non-assistable; preserve remaining-step, hook and onExit restrictions and the `TestInspectedStateNeverReachesSecretStep`, `TestInPodAncestryNeverReachesSecretRetry`, `TestBAllResolvedSecretRoutes` family.
Oberth persists ONLY cycle metadata. Overlay/patch bytes stay in server MEMORY and the run's step workspace, never SQL/WAL, backups, disk archives/spools, logs, events, notices, status blocks or error details.
Server collection clears memory; restart may reconstruct only from the newest qualifying held Pod as above, otherwise it refuses. Historical sealed metadata is not a promise that bytes remain available.
Defence in depth, NOT a proof: before sending any page, refuse if an exact declared/resolved secret value for this run occurs anywhere in the whole buffered patch, including headers, context or page boundaries.
Use run-bound secret resolution transiently; do not persist values, give the helper secret access or fetch another run's material. Unavailable resolution refuses; an empty value carries no material.
Reason `patch holds a run secret` (24); remedy `Remove the run secret from the workspace and request the patch again.` (69). No value, name or match excerpt is printed.
This does not claim to detect encoded, transformed or undeclared values. Equal privilege and channel confinement carry the guarantee; exact matching is an extra guard.
The agent reads at the last hold, retains the complete patch, confirms the final digest, and shows it to the person before committing; existing authorization needs no new prompt. Known-secret refusal is corrected, not bypassed through another export.

| Deciding test (future except S1 tests named above) | Removal control |
| --- | --- |
| `TestAssistPatchRequiresHoldExecAuthority`: ordinary/wrong-repo/revoked readers and revocation between pages get no body/file list. | Substitute run_get authority or cache it; the denied read must fail. |
| `TestAssistPatchMemoryLifetime`: terminal memory read matches last-hold copy; collection/restart removes availability unless a qualifying held Pod rebuilds it. | Serve stale/independent bytes or guess an empty overlay; lifetime/rehydration assertions fail. |
| `TestAssistPatchMetadataOnly`: synthetic body absent from SQL/WAL, backup, disk spool, logs, events, notices and failures. | Persist or emit any body in those channels; the canary assertion fails. |
| Existing secret-route family plus `TestAssistExportForbiddenPaths` and `TestAssistPatchModesAndTypes`: routes/.oberth/output/cache/pin/link/special-file refusal; .env.example accepted; executable bit only. | Remove the named rule, or compare all permission bits; its denied/allowed/mode assertion fails. |
| `TestAssistPatchExactRunSecret`: exact run value in any hunk/header or across page boundaries refuses before byte 1. | Remove whole-buffer matching or scan separate pages; the exact/split-value assertion fails. |
| `TestAssistPatchReviewBeforeCommit`: both skills/reference require last-hold read, complete review, final digest check, count meaning and binary remedy. | Remove each requirement; the guidance assertion fails. |

## 4. Landable slices and deciding tests

Every slice keeps the gate OFF until S6; no temporary duplicate resume path. For each removal control, undo only the named rule, observe the deciding test fail, restore it and rerun.

| Slice | Work and deciding tests | Removal control |
| --- | --- | --- |
| S1 — implemented | C7/model schema 9, exact cycle count, atomic taint/checkpoints, close rule/fixed causes and zero-cycle evidence exclusion. The six named S1 deciding tests above plus migration rollback/concurrency tests pass. | Executed 30 fix-round controls, including uniqueness/taint/audit, migration preservation, checkpoint loss, higher-generation close, terminal mutation, causes/CAS/native binding and zero-cycle evidence; all restored. |
| S2 | C5/C3/C2 protocol-3 loop, live resume-contract/help swap and dormant successor/relabel/F-snapshot-path REMOVAL together; replace service/holds.go's bare exec producer with the cycle op and delete the bare exec kind, store/fake mutation and contract intent; generation notices, close/restart reconciliation and abandon. `TestSameRunThreeFixes`, `TestFailedFixStaysHeld`, `TestAssistGenerationNotices`, `TestAssistResumeDispatchOnce`, `TestAssistHoldDeadlineUnchanged`, `TestAssistRestartMidHold`, `TestAssistRestartUnknownDispatch`, `TestAssistAbandonNoRerun`. | Restore one-shot return/old path, drop generation, replay after restart, renew TTL or rerun on abandon; corresponding second-hold/path/single-dispatch/deadline assertions fail. |
| S3 | C5/C6/C7 one entry hash snapshot, changed-file collection, server-memory map/diff, serialized folds, overlay delivery/manifest and verified rehydration. `TestAssistPatchAcrossPrivateSteps`, `TestAssistPatchPreHoldWritesExcluded`, `TestAssistPatchConcurrentConflictHeld`, `TestAssistPatchBoundsAndBinary`, `TestAssistOverlayRestartInTransit`, `TestAssistOverlayRehydrateHeldPod`, `TestAssistPatchAppliesAtC`, `TestAssistPatchFoldOutOfOrderRelease`. | Select max seq instead of the digest-chain head after out-of-order release, keep only the last Pod, sweep pre-hold writes, conflict-overwrite folds, compare all mode bits, deliver a missing map as C or trust an unverified manifest; respective assertions fail. |
| S4 | C1/C2/C11 run_patch AND equal-privilege/whole-buffer secret boundary together; CLI/browser display and metadata views. Section 3 tests plus `TestAssistPatchPagesBindDigest`, `TestAssistPatchReadDoesNotResume`, `TestAssistDisplayCountStepsActors`, `TestAssistMessageBounds`. | Weaken authority/channel/scan or page binding; auto-resume on read; hide count/actor or print ×0; matching assertion fails. |
| S5 | Versioned server skill, agent skill/reference and C1–C9/C11 plan alignment/parity. `TestAssistPatchReviewBeforeCommit`, `TestPatchCommitStartsUnassistedEvidence`, existing skill-manifest/guidance contracts. | Remove review/count/binary instruction, retain old live-hold flow or allow Assisted promotion; guidance/evidence assertion fails. |
| S6 | Activation walks ONLY: matrix below, existing C5 Pod-replacement/retry-authority reviews and real native qualification. | Remove each governing invariant and require the corresponding walk to fail before restoring it; no unit-test result substitutes for the walk. |

## 5. Required end-to-end walk matrix

Qualified installation, paired helpers and real source delivery; start at pushed C with explicit assist opt-in. These are required future walks, not claimed laptop results.

| Walk | Actions | Required observation / A–E |
| --- | --- | --- |
| 1 fix | Hold build, edit, read candidate, explicitly resume. | Same R/native UID, count 1/actor/build; current edit is in C→patch; Assisted never evidence. A/B/C/D |
| 3 fixes on same step | Size TTL for all commands; fail two edit/resumes, then pass the third. | Same R/Pod, generations/notices 1/2/3, count 3; causes visible, chronological edits/deletions preserved, original expiry unchanged. A/B/C/E |
| 2 steps | Fix build, then test in its private Pod; read at the last hold. | Same R, count 2/actors/steps; test received build overlay; final patch retains both edits after build Pod collection. A/B/C |
| Restart mid-hold | Restart before/after acceptance and after a lost resume reply. | Same surviving Pod, original expiry/workspace; verified map rebuild, correct count/closure; no automatic command replay or new Workflow. A/B/E |
| Abandon | Edit/read, abandon; repeat with blocked collection. | One release, no rerun, latest failure retained; available server-memory copy remains only until collection/restart. Otherwise bounded unavailable response; no fictitious helper retention. B/C/E |
| Failing fix | Exec exits nonzero; then explicit authored rerun fails. | Exec cause/exit keeps hold; helper result or higher generation closes prior cycle failed/unknown and permits the next fix; no automatic retry. A/B/E |
| Secret probe | Probe secret routes/.oberth/outputs/caches; exact synthetic run value; revoked/ordinary reader and encoded unknown value. | Refuse routes/files and exact match before any page; other values confined to equal-privilege channel, with no scanner-proof claim or persistent body. C/E |
| One commit → green → promote | Read at last hold, confirm final digest, show patch, make one F commit, push run=1, observe RF and explicitly promote F. | One agent fix commit/push; RF has no overlay/cycles/resume and must pass; R cannot promote; normal tested-F promotion/publication receipts. C/D |
| Restart with overlay in transit | Restart after A release before B delivery; repeat with B already held after receiving the overlay. | First case refuses delivery with reviewed-patch remedy; second rebuilds only from B's verified manifest/files. No silent C-only fallback. A/C/E |
| Patch read after terminal success | Compare a terminal memory read to the copy read at the last hold; then collect/restart. | Digest matches the final run metadata; later missing memory refuses without a post-terminal helper promise. C/E |
| Two held siblings | Fix disjoint paths and release the later cycle first; then probe same-path edits in both. | Folds serialize, combined patch includes both disjoint fixes; stale same-path conflict keeps the second hold and never overwrites the first. A/B/C/E |

Walk controls remove same-ID retention, fold/manifest correctness, generation/close, no-replay, failure retention, privilege/channel, whole-buffer match and evidence exclusion respectively; each affected row must fail.
Measure helper close, native collection and finalization separately. Hold expiry bounds cooperative waiting, not collection; Pod loss is a fail-closed case rather than server-restart survival.

## 6. TRIZ

1. Function: same-run iterative fixes, attempted-cycle attribution and one combined reviewable patch. Each cycle/manifest/map/read field carries one of A–E; S1 supplies the durable foundation.
2. Harm: remove deadlocking helper handoff, fictitious terminal helper retention, inexact-count compatibility, duplicate run metadata, per-exec snapshots, permission-bit noise and read-side hardening outside equal privilege.
3. Contradiction/separation: free edits versus clean evidence is separated in time by unassisted RF; bytes versus disclosure by actor/channel; cross-Pod lifetime versus no persistence by server memory plus verified held-Pod rebuild. Missing bytes refuse.
4. Resources: existing writer/audit/CAS, count rows/seq, native deadlines, source delivery/manifests, held workspace and the server's required whole-patch buffer. No new byte store, helper service or queue.
5. Trimming: one hold-entry snapshot, one memory map, one server diff; the before/after digest-chain head owns current metadata. S2 removes the dormant live-hold path with its replacement, and S4 lands read plus boundary together.
6. Ideality: fewer commits/run identities, exact history and useful patch with no new disclosure role or persistent bytes. Ordinary unassisted runs add no capture work; .env.example is not refused heuristically.
7. Five questions: function = A–E; separation = time, actor/channel, system level and read-versus-release; copied instead of imported = none; claimed unmeasured = no future behaviour presented as delivered; temporary/compatibility/unowned additions = none, owners named per slice.
8. Guard: S1 tests/30 executed controls and future named S2–S6 tests/controls/matrix are explicit. No scanner claim, source-code guard or laptop test replaces existing C5 reviews and real activation evidence.
