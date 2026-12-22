# C6 — Source delivery

## Purpose

C6 retains the exact admitted Git source and delivers a private working copy through a
native Argo input artifact to each consuming Pod. It also owns the bare cache, accepted-push outbox,
exact object reads, promotion checkout mechanics and Git publication operations used by
other components. It does not schedule runs, execute repository commands on the server,
resolve workflow dependencies, grant credentials, install controllers, collect output
artifacts or create source claims and checkout Pods. Repository YAML declares source
inputs and paths; Argo extracts them. Private promotion checkouts serve merge
preparation only.

## Owned data and public contract

C6 also owns runtime `internal/gitssh` and `internal/sshserver`; only C6/C11 consume
them. Pure name/object contracts stay in the shared packages.

The [Shared contracts](README.md#shared-contracts) are normative for shared admission,
plan, step/attempt/count, failure/retry, actor, source, Git, event, identity and
runtime-configuration types. Local descriptions below specify component behavior and use
those definitions; they do not define rival DTOs.

- **Recorded source.** A step gets the tested commit, its run ref, the default-branch
  head at admission and the tag set at admission. Other branch heads are absent.
  Revision, descriptor, binding and receipt values live in
  `internal/sourcecontract`. The sealed prepared admission is the complete source
  description stored with its run.
- **Git retention.** C3 stores admission and the run, then calls its own one-method Keep
  port with the sealed source bindings before native Create. C6 derives roots
  from those bindings and their checkout inventory, verifies and pins them with one
  Git transaction per repository. Run refs use `refs/oberth/keep/<run-id>/<object-id>`;
  Git keeps those objects alive. Release and bounded reconcile stay inside the cache and
  use its existing lock and GC pass, with an injected live-owner reader.
- **Native ownership.** **Delta:** C3 supplies C4's PreparedAdmission as the durable
  source binding; C5 records the created Workflow name and UID once on that run,
  including after crash adoption. Load authenticates its Pod and matches that exact
  native identity and admitted input.
- **Load wire.** Dedicated source HTTPS serves only `POST /api/source/v1/load`. Body is
  `{"locator":"<run-id>","descriptor":{"version":1,"kind":"main"}}`; a pin descriptor
  instead has `kind:"pin"`, `repository` and `commit`. The request locator names the run
  owning the caller Pod's Workflow and selects that run's recorded source binding.
  Locators are public selectors, never credentials. Bearer identity comes only from
  `Authorization`. The bounded standard decoder refuses unknown fields and trailing
  JSON; null means absent and required typed values validate once. one shared decoder
  serves the endpoint, plugin descriptors and receipt objects. Native Workflow decoding
  remains C4's separate contract.
- **Completion and errors.** Success is `application/gzip`, followed at EOF by exactly
  one `Oberth-Source-Receipt` trailer: raw URL-base64 JSON
  `{version,locator,descriptor,stream:{admission_digest,payload:{kind,index},digest,bytes}}`.
  `digest` authenticates transmitted bytes; `bytes` counts regular-file payload, not
  compressed length. Missing receipt means failure even after HTTP 200. Pre-stream
  errors are `{version:1,code}`: 400 `invalid_request`, 401 `unauthenticated`, 403
  `forbidden`, 501 `not_configured`, 503 `unavailable` with `Retry-After`. Other methods
  get 405. After streaming starts, failure withholds the receipt. Only authenticated server-side terminal failures record C8 evidence: an exhausted 10 min total delivery deadline returns 502, and a broken source stream withholds completion. Retryable 503s, including 10 s authorization or lookup phase expiry, capacity and immediate database errors, never create receipts. Successful delivery records supersession before publishing completion; receipt-write failure is logged and never withholds a completed delivery. Lost receipt evidence is unknown through C8 health, independently of index writes; authorization refusals, authored limits and client disconnects create no evidence.
- **Plugin process.** `cmd/oberth-source-plugin` receives one absolute Unix socket
  argument. Argo gives this plugin container exclusive ownership of the socket directory.
  Startup reclaims only an existing socket owned by the plugin's effective UID, without
  dialing; files, directories, symlinks and foreign owners refuse unchanged. Its final
  socket appears atomically at mode 0600 from a private staging directory, using a
  no-replace hard link. Close checks the published inode before removal. A hard-link-capable
  socket filesystem is required; Argo supplies an emptyDir. Native Unix path bounds apply;
  Linux directory-fd binding keeps long parent paths valid without extending the final
  name. Other Unix systems refuse a staging bind exceeding their native path limit.
  `Load` writes a private adjacent temporary archive and publishes it by
  rename only after EOF, receipt and SHA-256 verification. Argo owns extraction/modes.
  `IsDirectory` returns false; Save/Delete refuse; no output/list/stream backend exists.
  Public executor configuration is `OBERTH_SOURCE_ENDPOINT`,
  `OBERTH_SOURCE_SERVER_NAME` and `OBERTH_SOURCE_CA_PEM`. Identity comes only from
  the Pod-bound token at the fixed path Argo mounts in the plugin init container;
  reopen that path for each request or retry so projected-volume rotation works.
  There is no environment override for the token path.
  The server resolves the authenticated Pod to the recorded Workflow UID. No
  inline token, auth command/provider, arbitrary cluster URL or alternate identity.
- **Git ingress and events.** `Cache` owns canonical bare repositories, private
  tracking/custody refs, public-ref ownership records, managed Git configuration and
  receive reservations saved to disk. `ServiceRunner` accepts upload-pack and
  receive-pack only. `ReceiveEvent` retains stable ID, actor/fingerprint, canonical
  repo, `RefUpdate {ref,old_sha,new_sha}`, assist request and exact `ReleaseAdmission
  {default_branch,sha}`. Callbacks use event ID for idempotency; replay preserves
  original attribution and admission. C6 records preparation and final settlement
  durably; corruption quarantines the affected repository. Ref-change callbacks notify
  consumers after changes; they do not grant source access.
- **Other Git consumers.** Exact blob/policy reads, ref inventories and guarded pruning,
  archive/removal, issue-trailer reads, `PreparePromotion`,
  `RemoteRef`, `SyncBranch`, `SyncTag` and `PushPromotion` remain narrow mechanics. C2
  owns authorization, audit and publication retry policy; C6 supplies exact objects,
  merge/conflict evidence and target checks. Promotion has one source; no train
  port. No new user CLI, MCP tool, run state or source event stream is introduced.
  Existing CLI/API adapters remain in C1/C2/C11. The
  source authorization failure metric uses fixed codes
  `unauthenticated|forbidden|unavailable`. unavailable uses the fixed reason values:
  `export-slot|auth-cap|transfer-slot|other`, with no unlabelled unavailable aggregate
  or identity labels. Counts include post-stream failures, not just retry replies.

### Receive settlement

**Delta:** Every received push ends accepted or rejected; a transport exit leaves
no third outcome. Accepted means admitted, prepared and committed: its exact
objects and attribution are retained and delivered once, immediately after
acceptance, even if its reply is lost or the pusher's connection is gone.
Delivery does not wait for a reconnect or restart. Rejected means
public refs are restored, the reservation is rejected durably and nothing is
delivered. A late client or transport failure cannot reverse an accepted push.

The reservation saves the initial reference values and each receive transaction's
exact prepared reference/value set to disk before the reply. The receive hook
refuses a push that names one reference twice. An update counts as applied
only when its reference changed since the reservation and equals the requested
value. Recovery decides which work was prepared from the stored transaction
sets, never from current refs, a transport exit or an in-memory flag. Retain
accepted events until their consumer has handled them; rollback and restart
cannot lose, replay or misattribute a push.

An unreadable reservation blocks its repository and reports that fact with the
existing receive-outbox repair remedy. Its read view still supplies the record
ID. An authorized administrator may abandon that ID with an audited reason,
following the [outbox repair contract](#git-consumer-interface-c6-owned).
Repair never invents an accepted outcome or delivers unverified work.

### Git consumer interface (C6-owned)

**Delta:** the method signatures, value types and three typed Git errors are pinned in
[Shared contracts](README.md#shared-contracts). `internal/gitport.Git` is the only
cross-component Git port; C11 injects a C6 adapter, and C2 wraps it in its own consumer
interface. No concrete cache import is required by C2, C3 or C10. Pure identity
validation lives in `internal/reponame`.

The Go declarations in `internal/gitport` are the method and value contract;
dependencies.json records their ownership and consumers without repeating them.

Errors are `gitport.AbsentError` (missing file/ref/commit), `gitport.AuthorRefusalError`
(permanent invalid author input), and `gitport.UnavailableError` (I/O, lock or
cancellation). Mixed joined causes remain unavailable; absence never conceals an I/O
failure.

Git push options accept `oberth.assist=1|0`, `oberth.run=1|0` and `oberth.file=<path>`.
The file requires `oberth.run=1` and a branch; default and routed release files refuse.
Bare, duplicate, conflicting, unknown and retired options or boolean aliases refuse.
Without an explicit run request, push policy still governs (operator/installer always
run, agents park). Assistance never requests CI. File selection adds no automatic trigger.

**Delta:** Receive outbox observation and repair belong to C6, exposed by the
existing C1/C11 tools and commands. Abandon completes rollback of applied
changes from rejected or unprepared work before moving or removing the record
and clearing its repository block. If rollback cannot be proved or completed,
keep the record and block, and show the manual repair remedy.

## Allowed dependencies

C6 uses the exact C6 allowlist in [dependencies.json](dependencies.json). Internal C6
calls are allowed; sourceplugin uses only the source protocol/strictjson and artifact
RPC, kubeconfig parsing, HTTPS and local staging. sourcedelivery uses sourcecontract,
native types and bounded read/auth clients. gitcache uses shared
identity/model/retry helpers and native Git I/O. C6 never imports C1–C3/C5/C7/C9/C10/C11
implementations. Catalog, policy, settlement, persistence and publication ownership are
injected callbacks. C3 owns the one-method Keep port, taking the run owner and
sealed source bindings rather than a separate list of revisions. C6 receives a
live-owner reader from composition. No shared source persistence port is built.
Runtime configuration comes from the strict server configuration,
returned as copied values.

## Invariants and budgets

Use the declared commands of the [paired runtime build](c13-own-pipelines.md); do not
discover the entrypoint of an Oberth image through a registry at execution.

### Source guarantees

- **Exactness:** every step receives exactly the main and pinned revisions admission
  resolved. Each step gets its own private copy of the admitted source, including pinned
  sources, in Pod-local storage. Committed files are delivered without write permission.
  A step may create or replace files in its copy; nothing it does there leaves its Pod
  or changes what another step receives.
- **Retention:** those objects survive branch changes, deletion and GC for the full run,
  native retry and hold lifetime.
- **Exclusive loading:** only a Pod owned by the exact Workflow name and UID recorded
  for the run may load its admitted source.
- **Crash safety:** interruption never changes source identity or leaves an owner pinned
  forever; unknown state and failed reads never authorize deletion.
- **Release:** refs are removed when their owner is terminal.

### Source operation

- **Order:** store the run and complete sealed admission first, Keep all roots in every
  repository next, and Create only after Keep succeeds; crash recovery repeats Keep
  idempotently before adopting a found owned Workflow. It never creates a
  replacement; a confirmed absent Workflow fails with a rerun message.
- **Identity:** C5 records Workflow name and UID exactly once at Create acknowledgement
  or adoption; a replacement cannot rebind the run.
- **Lifetime:** release after the run is terminal and native exit handlers finish; holds
  keep it live. Load returns 403 for a terminal run and retryable 503 before UID
  recording. A rerun owns new refs and says to push again when its recorded commits are
  unavailable.
- **Handoff:** outbox and promotion consumers take their own refs before the run
  releases its refs, without a combined obligation ledger.
- **Recovery:** refuse repository removal or archive while keep refs exist, naming their
  run. After restore, re-pin all stored non-terminal runs before deleting unowned refs;
  a failed read or re-pin stops deletion.
- **Git transaction:** verify admitted commit roots before one update-ref transaction
  per repository under its lock; name refs by object ID and reconcile in the bounded
  existing GC pass.

### Checkout snapshot

**Delta:** record the checkout inventory once at admission: tested commit, the run's own
ref, the default-branch head and bounded tags as of admission, including tag objects and
tags not pointing to commits. Deliver that snapshot without other branch heads; never
refresh its facts at Load. Tag refs keep their own objects alive; Load fails closed if a
recorded tag object is gone. The receipt binds the recorded admission digest and
delivered payload digest. Assisted main-source delivery composes C with one server-memory overlay; pins and ordinary runs keep their sealed stream. The map key is the current owner run ID, even when a terminal-failure successor retains its predecessor locator. Folds serialize in explicit release order, independent of cycle sequence, and stale same-path preimages keep the second hold. C ignore rules govern paths absent from C, including build outputs already present at hold entry; changed rules grant no authority. A bounded server read of C's tree modes distinguishes absent paths from omitted symlinks and gitlinks, and refuses changes overlapping unsupported C entries before sealing or dispatch. Only ignore-matching tracked paths join the private manifest so tracked edits remain candidates. The C tree read is capped at 100,000 entries and 8 MiB of metadata. Text and binary changes, deletions and executable-bit changes use a bounded server diff without Git on the step tree. Binary bytes use Git binary literal records; submitted Git literals and deltas are checked against the same expanded file bounds before application. Bounds are 256 paths, 5 MiB per complete file, 7 MiB each of preimage/replacement bytes, 4 MiB full patch and 14 MiB helper frames, 30-second collection and 100,000 inventory entries plus 256 candidates; links, special files and .oberth changes refuse. C ignore text is bounded to 32 KiB and the private manifest to 64 KiB. Server memory has a 491 MiB aggregate cap, including retained maps, base blobs, optional export snapshots, patches, in-flight delivery references and 72 MiB work reservations; refusal says `assist memory busy; retry resume`. At most 256 run maps retain metadata. Successful archive completion and observed native loss drop run memory, including already-collected Workflows. The receipt binds `Oberth-Assist-Manifest` by optional `manifest_digest`; the plugin verifies it before writing private helper state. Before sealing, private mode-0600 checkpoints in the server data directory persist the private resume overlay; export provenance is recorded per contributing step, using its sealed secret-route/grant facts and the patch-only helper's submitted-only capture contract, with additional configured exact-value checking; unavailable export checks never refuse sealing or resume; blocked parts name their step in the accepted resume note, and the other parts remain readable with --step; private per-step snapshots share a 7 MiB/256-file bound, and source recovery remains independent of optional export; optional export admission limits its whole published file to 28 MiB and reserves another 28 MiB of physical replacement headroom within the existing 64 MiB disk cap; before a source save consumes that headroom, the owner atomically compacts published optional bodies across runs and projects both retained source records without optional bodies, still charging old plus replacement at every write; source bytes and restrictive provenance remain, including when a live memory state predates disk compaction; new restrictions reach the repair caller before dispatch; evicting snapshot bodies retains an unknown blocker for every subsequent edit, including another edit by the same step; each run retains at most two records within 56 MiB and the existing 64 MiB global disk cap; checked digests and provenance never come from helper recovery; the directory is mode 0700, capped at 64 MiB and 256 runs, retaining only the durable head and one write-ahead candidate per run. A restart verifies the current metadata chain head, run, commit, native UID, version, file stamps and recomputed diff in its recorded emitter format before restoring; an absent PatchFormat field means the released whole-file encoding (0), while new source edits record insertion/deletion-minimal unified encoding (1). No-op previews and sealed recaptures retain their recorded encoding and digest. Recapture selects the target cycle by its sealed chain, independent of the current head; checkpoints carry forward chain-to-format records from the committed predecessor within the existing byte bound, preserving formats after full source records are pruned. If an old writer already pruned a cycle before recording formats, recapture checks the defined whole encoding first, then unified, requiring the exact sealed chain, patch digest and size; any recorded target format remains authoritative. Older metadata-only runs can still recover from a verified live held consumer. Collection and native loss remove checkpoints. Missing or invalid bytes refuse delivery with `assist source unavailable` and `Push your reviewed patch for a fresh run.` No C-only fallback exists. Fresh assisted deliveries share the per-run sealing gate without a patch-work reservation. Successful source policy is cached once per run; only fixed source-bound refusals are cached. Capacity and transport failures retry on the next delivery. Optional policy cache commits measure headroom against retained cache charges, leave 72 MiB for one patch-work reservation, and discard headroom refusals without caching them; in-flight work still counts against the 491 MiB aggregate cap. The server persists the main-source manifest digest with its verified physical-Pod delivery record; pin deliveries preserve it. Capture, preview and recovery authorize local manifest bytes only against that server record. Missing or mismatched manifests remain unavailable for the Pod lifetime, including later hold generations. An unchanged workspace may resume without capture policy; edits require reverting them or repairing source delivery, without blocking the patch chain.
A live commit resume replaces the full overlay with the bounded delta from the
admitted commit to the parked descendant. It stages the descendant's server
checkout directly for the held helper. Subsequent Pods receive the original
source plus the recorded overlay through normal delivery.


Submission declares only Keep; cache release and reconciliation use an injected reader
of live run owners.

### Native schedules

**Delta:** Schedule parents stamp locator `scheduled`; Load resolves it to the caller Workflow's run with
every ownership check. Pins refuse. A live owner with gone source stops deletion only in its
repositories. A manual schedule trigger uses ordinary admission; force bypasses no source or grant.

### Git and endpoint budgets

The same validated concurrent-run count sizes C1/C7 budgets for separate agent identities.

- Authorization retains two in-flight calls per verified Workflow and a global H
  bound; excess returns immediately. Live Pod/run ownership and sealed admission
  select source. No cached authorization decision or repeated admission exists.
  `sourceDelivery.concurrentRuns` (CLI `--source-concurrent-runs`) is 1..100, default 4;
  runtime uses `source_delivery.concurrent_runs`. Derive E=ceil(N/16), T=2E, A=T+E,
  H=max(32,N+T), W=16: 4 gives 1/3/2/32/16, 30 gives 2/6/4/34/16, 100 gives
  7/21/14/114/16. Zero, out-of-range or independent tuple knobs refuse install/startup.
  Non-default or changed sizing adds one Review row; save only explicit choices.
  Admission and broker budgets are independent. **Delta:** reserve building archives atomically before E;
  A includes builds, ready and reader-held files. Identical full bindings join one
  bounded build; only idle entries evict. Last-waiter cancellation and shutdown join
  cleanup. T covers a whole load; release E before network writes. Every capacity,
  repository or repair wait propagates per load and triggers live authorization plus
  digest equality before any source bytes; ready hits retain their own wait fact.
  No limit gates run submission. Older charts accept omitted/default sizing without a value.
  A=T+E covers assist builders outside T; status shows N and the tuple. T=2E permits
  build/write overlap. H>=N+T allows initial authorization plus active rechecks, while
  the per-Workflow two-auth and sixteen-waiter guards stay fixed. Repository gates
  still serialize builds in one repository; extra E helps independent repositories.
  Installation requires A * 544 MiB + log retention budget + 2 GiB state/evidence reserve + 2 GiB spools/mirrors/scratch reserve to fit storage.size; upgrades expand the existing PVC first or lower the budgets.
  `TestSourceSizingDerivesOneConsistentTuple` checks every sizing input; the opt-in
  `TestSourceDeliveryBurstMeasurements` measures real cold delivery for N=30/100.

- Main delivery contains regular files plus sanitized detached `.git` history, index and
  the recorded checkout snapshot. Never export hooks, remotes, credentials, private refs
  or repository configuration. Main skips symlinks/gitlinks; pins reject them and
  contain no `.git`. Pins are private copies at admitted `/work/sources/<name>` under
  the same source guarantees; at most four, each 128 MiB / 4096 files. Main is 512 MiB including delivered metadata. Pack
  output and traversal metadata each retain their 512 MiB guards; no source ref-count or
  undeltified-history cliff. Exact file reads are at most 1 MiB and paths at most 4096
  bytes. **Delta:** pack overflow is a terminal 403, not an endless 503 retry.

- Active snapshots outlive concurrent ref release and GC; repository locks never span
  network sink writes. Cancel, close and join owned workers. Export has one 10-minute
  total deadline and one-minute write bounds; authorization phases have 10-second
  bounds. Reconcile uses bounded owner pages inside the existing GC pass. **Delta:**
  staged archives cap main at 544 MiB and pins at 160 MiB (payload limit plus 32 MiB
  framing allowance). Scratch shares the data filesystem with demanded fetches,
  backup and retained data. PVC requests and temporary-volume limits do not bound
  it. The installer checks the source, log and state budgets together. Peak headroom and
  native scratch still need qualification. Stream blobs into local archives;
  remove Git scratch before releasing E; failed cleanup retains E with A until removal succeeds. Directories/files are 0700/0600. Startup
  removes owned interrupted exports; cleanup failure refuses startup. A first clone or a refresh fetch runs under the server lifetime for at most 30 minutes within the one-minute idle bound, one per repository, and later callers join it; a caller waits at most its deadline (at most 30 seconds for a refresh) and is told the transfer continues once the forge is sending, a refresh fetch that ends at its bound is recorded as a forge failure, and a transfer imports nothing when the upstream address changed and announces its refs, when no caller took them, only while the repository is registered under the same ID. A default head the cache holds is not fetched again. The default-head read of a pin, a release's ancestry, and a default-branch or tag push runs its forge commands as repository jobs in the same way, one per forge address, catalogue ID and default branch, and a head object fetched from an address that changed meanwhile is not imported; its caller waits at most 30 seconds within its context, sharing one bound across the head read and any object fetch. An eligible recent cache that already reaches an ordinary pin keeps the three-second head wait; new uncached commits, pins without an eligible local proof, independent default proofs and rewritten-head checks get the full forge wait. A short-wait caller leaving a shared job does not shorten a later required live read. Admission adds a fixed ten-second reserve for the decision and bounded refusal report (40 seconds total), and production runtime settings must retain that minimum. The bound covers the SSH dial and handshake (ten seconds each) and ten seconds for the response and local checks. Independent default proofs use the same bound, including registration. Forge wait logs use the existing head, object and refresh phases. Release admission, including administrator reruns, requires a fresh forge answer and reachable commit; no cached ref or saved answer may authorize it. Without an answer it refuses until the forge answers, with no automatic release retry. Conditional step credentials require fresh forge proof. A completed operator default receive can prove its applied post-push head, bound to its ready durable receive, prepared ref, operator permission and exact current head; it must extend the live forge head or bootstrap a verified empty forge. Other admissions require reachable ancestry from the fresh forge head. Unknown proof withholds the credential and still admits the run. No cached ref or saved answer authorizes them. Ordinary pins and non-release-tag pushes decide as C3's source binding says; default updates require the live rewritten-head check. The existing per-store head owner orders evidence by identity (address, catalogue ID and default branch), invalidation generation and affirmative observation serial. An unchanged affirmative head advances only the serial; a different head, absence or hard failure advances the generation and durably clears the older tracking binding before publishing the observation; failed invalidation refuses admission. Clearing the binding preserves its original inventory time and existing demand reuse for 45 seconds without granting proof. Consistent matching tracking refs can establish equality even with expired trust, without renewing it. Every committed snapshot, registration mutation and confirmed publication/recovery advances the generation, including no-change and away/back transitions. Registration scopes fence lookup and store creation before enumeration and through the mutation receipt, including when no store exists. Each pin resolves registration once; its captured scope versions and identity fence subsequent evidence checks without transport setup. Unchanged SSH configuration retains its existing durable file. A refresh captures generation and serial before I/O; import requires the same identity/generation and, after any intervening affirmative read, a validated nonempty default exactly equal in object and commit to that head. The repository gate precedes the evidence mutex; comparison, mirror import and trust publication share the same fence. Incomplete import/recovery supplies no proof, also after restart. A compatible import preserves an already committed head, its serial and original time under the new generation; snapshot time is its upstream completion time before import waits. Each proof independently requires age in inclusive [0,15 minutes]. Direct results retain their original tokens even when retention rejects them; validate before object follow-up, at selection and after ancestry. Another compatible observation alone does not invalidate ancestry. A superseded result may select already completed current evidence once within the original deadline, otherwise refuse without retry or extra upstream work. Supersession reports source evidence changed, with a same-push retry remedy. Caller cancellation and cache shutdown retain their own causes. Other default-head policies never substitute saved answers for their live read. An unattended admission read fetches a missing head object only while its proof is current. No head read starts a speculative refresh; ordinary, quiet and unattended demanded refreshes retain their existing first-taker notice ownership. A refresh accepts an empty forge only while the cache has no forge-tracking refs; accepted local heads and retained objects do not block bootstrap and remain unchanged. Once forge history is tracked, an empty refresh or live default-head read refuses and preserves all cached history, even with a recent refresh or a saved absent publication predecessor.

- Plugin trust is an explicit HTTPS origin/CA/server name, without proxies, redirects or
  system-root fallback. Dial/TLS handshakes have 10-second bounds; response-header wait
  follows Load context. Retry 503 and refused/reset connections before response headers inside Load:
  full jitter, Retry-After floor
  capped at five minutes, cancellation throughout. **Delta:** use a backoff ceiling of
  two seconds; ordinary busy waits are 1–3 seconds. For `POST /api/source/v1/load`,
  capacity replies use Retry-After 1; `other` uses 10. Longer header floors remain
  exact, up to five minutes. Capacity waits use Load's deadline; no template retry. No
  receipt means discard; fixed diagnostics disclose no bearer or raw dependency body.
  A transport reset, timeout or unexpected EOF during the body discards private
  staging and restarts delivery from the run's durable admitted binding in the
  same Load, using the same backoff, waiting log and step context.
  A body read with no bytes for 30 seconds counts as interrupted, independently
  of TCP keepalive; progress starts the next read's idle allowance.
  If Load has no deadline, the first interrupted body starts one 20-minute
  deadline for all remaining requests and waits. Server request
  cancellation aborts the HTTP stream; it never completes a receiptless body.
  A clean EOF with a missing or invalid receipt, a digest mismatch, a source
  refusal and a storage error remain terminal. No server retry or queue is added.
  A step starting during server restart waits within its own deadline, without
  consuming native retries. Log `waiting for the Oberth server` every 30 seconds.
  Request scratch is removed when that call ends; no cross-call scratch owner is kept.

- Git receives reserve durable actor/admission before mutation, retain gate failures and
  replay before refresh can overwrite attribution. Only public heads/tags may change;
  tags are creation-only and retain raw tag identity. Default/reserved branch deletion
  refuses. Current control-plane bounds stay: 256 updates/receive, 4096 public refs,
  255-byte ref suffix. Bounded deletion recovery and invalid-ref sanitation remain
  safety behavior. These receive bounds are distinct from source-history export limits. Topic pushes use cached state without a session refresh; default pushes always reach the gate and check the live forge head and fast-forward ancestry. Own pins read the live default head when the cached head is outside its trust window. Topic publication and sync read the live target head and lease that exact head only when it is an ancestor of the tested commit or belongs to the at-most-16-head set durably recorded by the original receive; inherit earlier heads only when the received old object equals the previous accepted new object; refresh cannot replace that receive evidence. A deleted target is created only when that receive recorded absence. A topic also needs a live forge default head and cannot seed an empty forge.

- Older branch results cannot overwrite a newer mirror head. Branch head check and
  publication share the repository lock; branch force-sync is an explicit existing
  operation. Only the first-ever attempt skips the recovery preflight; topics still require their live-head policy check. Explicit retries and interrupted attempts read back before local evidence checks. Tags and promotion targets never force-push. Only the default branch may publish to an empty forge; another ref needs a live default head at each publication attempt, including an explicit retry after bootstrap. Promotion retains its exact
  planned base/result, conflicts and object pins. A target in the tested commit's history and committed before it fast-forwards to that commit, with no merge and no promotion run; otherwise the merge takes the tested commit's committer date, or one second after the base's when the base is not older, so a repeat writes the same commit and Go pseudo-versions rank it above the base; C2 decides whether to
  reprepare/retest. Git commands use sanitized environment and managed no-detach
  configuration. Cancellation preserves its cause, kills the pinned command group and
  reaps it. Only receive-pack runs hooks; its supervisor also stops and reaps detached sessions.

Validate names with `internal/reponame`, object IDs with `internal/gitoid`, and refs and
relative paths with C6's validators once before Git commands, file paths or URLs. Reuse
validated values and pass arguments directly; never interpolate caller text into shell
scripts. A started push prints its watch link; a parked push explains `-o oberth.run=1`.

## Inspections

The requirement sentence is the inspection contract. These inspections are planned.
The push inspection interrupts receive before and after durable preparation and
commit, including client loss and transport failure after acceptance. Restart
must settle from the reservation alone: accepted objects are delivered once;
rejected refs are restored and never delivered. Lose the reply after acceptance
and prove delivery proceeds at once without the client; damage a reservation,
inspect its repair ID, abandon it with a reason and prove the repository unblocks.
Prepare several transactions with different reference sets, including a ref
already at its requested value, and verify the applied test and exact delivered
subset. A repeated reference must refuse in the hook. Interrupt rollback during
abandonment and prove the record survives until restoration completes.

| Requirement | Inspection |
| --- | --- |
| [REQ-C6-001](REQUIREMENTS.md#req-c6-001) | `TestExplicitGitIdentitiesContract` (contract_test) |
| [REQ-C6-002](REQUIREMENTS.md#req-c6-002) | `TestFreshUpstreamPolicyContract` (contract_test) |
| [REQ-C6-006](REQUIREMENTS.md#req-c6-006) | `TestPinnedGitInteroperabilityContract` (contract_test) |
| [REQ-C6-008](REQUIREMENTS.md#req-c6-008) | `TestBoundedGitTransportContract` (contract_test) |
| [REQ-C6-009](REQUIREMENTS.md#req-c6-009) | `push` (walk_step) |
| [REQ-C6-010](REQUIREMENTS.md#req-c6-010) | `TestExactRecordedWorkflowSourceContract` (contract_test) |
| [REQ-C6-011](REQUIREMENTS.md#req-c6-011) | `TestValidatedGitInputsContract` (contract_test) |
| [REQ-C6-012](REQUIREMENTS.md#req-c6-012) | `push` (walk_step) |
| [REQ-C6-013](REQUIREMENTS.md#req-c6-013) | `server-restart` (walk_step) |
| [REQ-C6-014](REQUIREMENTS.md#req-c6-014) | `push` (walk_step) |

`TestKeepBeforeCreateAndCrashRetry`, `TestKeepPreservesEveryRootThroughGC`,
`TestRunRefsReleaseAfterExitHandlersAndHold`, `TestPublicationPinsBeforeHandoff` and
`TestRestoreRepinsBeforeDeletingOrphans` cover source lifetime. One Keep contract runs
against its fake and real Git implementation. Load controls change run, Workflow UID,
commit and descriptor separately; a terminal run gets 403 and missing recorded UID gets
retryable 503. `TestValidatedGitInputsContract` supplies argument, path and URL
injection cases and proves no child command or filesystem effect. The `push` walk checks
both the started-run link and parked-push next action. The server-restart walk restarts the server while several real source-consuming
steps start, expects waiting rather than connection failure, and requires the run
to finish green within its own deadlines. Real source delivery includes
writable plugin scratch, main history and pinned-source contents.

`TestServerStopDuringLargeSourceDownload` interrupts an observed partial archive,
reopens the real store and serves the same run through HTTPS with fake Argo.
`TestSourceCorruptionAndRefusalStayTerminal` pins terminal, value-free failures.
The opt-in `test/ops/source-stop.py` observes a real private partial archive in a
disposable walk cluster before stopping the server; a download that finishes
before the measured outage is inconclusive, never proof of recovery.

## Retired terms

Source manifests and lease journals → sealed admission and Git keep refs;
checked-binding proof → run Workflow name/UID; fragments → native templates.

### Fix and resume

Load keeps the original locator embedded in the shared Workflow and follows accepted successors to serve the current owners F binding. Native namespace, name and NativeUID still match the authenticated Pod owner. Pending/Running Pods alone can load; carried terminal Pods cannot obtain F. An ordinary rerun stamps its own locator and has no resume origin. Main bindings move to F; pinned bindings remain equal. Live-held fixes retain C and its locator; source delivery applies the memory overlay to later consumers. Terminal-failure retry retains the pushed-F successor behaviour above. Pins never receive assistance edits.

Source and receive owners emit one final fixed-size summary per request or physical
job. Phase waits and service are separate; health counters precede a nonblocking
summary enqueue to the 128-entry maintenance notice channel. Detail is UTF-8 safe,
at most 2 KiB with an explicit truncation flag; drops are exposed and logs are lossy.

Read the combined patch while the last hold is live and keep the local copy. Its complete
digest must match final metadata before person review and one commit. Private checkpoints survive
restart until collection or native loss; terminal reads recheck authority and the server-checked patch digest. Startup
and ten-minute sweeps reclaim unpublished files and checkpoints for purged or collected native
owners. Each pass has a one-minute bound; lookups run outside the storage lock and failures
retain bytes for retry. Unsafe or unreadable files move to private quarantine, excluded from live
caps, with a warning. Missing checkpoint deletion succeeds without syncing. Unarmed, unassisted
runs never wait on checkpoint errors; armed or assisted runs retry cleanup at most three times,
then release with a warning for periodic reclamation. Server state shares one owner/own-Pod-group
permission rule, with no other access or group execute on files; new state remains 0700/0600. Missing
bytes refuse; the agent follows the reviewed-patch fresh-run remedy. Ordinary fresh F delivery
has no overlay, cycle or resumed origin. Only main-source consumers in the assisted R receive
C+overlay. Patch bodies never enter Git cache, SQL, backups, logs, events or audit records.

The client Git SSH helper retries only a proved refused initial TCP dial for at most
75 seconds, with one diagnostic after two seconds and cancellation throughout. Its
forge-side invocation retains its existing bound. Pins precede dial; DNS, handshake,
identity and Git-session failures never restart this loop. Startup/drain refuses before
Git or receive auditing; a lost push reply says unknown and names `git ls-remote oberth`
to compare current refs before deciding to repeat. Native Git transports are not wrapped.

A push can supersede an in-flight default-head policy read. Repeat the read
within the original refresh wait while the same registration, forge identity
and default branch still apply.
