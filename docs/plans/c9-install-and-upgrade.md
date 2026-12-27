# C9: Install and upgrade

## Purpose

C9 turns reviewed installation choices into a working deployment and maintains it
through upgrades, rollback and backup. It owns `internal/installer`,
`internal/setuptui`, `internal/secretstore`, `internal/kubeconfig`
and `charts/`. Plain prompts end with a review
screen; unattended commands use the same engine. C9 does not create clusters,
install host prerequisites, manage ingress, schedule runs or rewrite workloads.

## Owned data and public contract

The [Shared contracts](README.md#shared-contracts) define shared values. C2 owns
authority and grants; C5 owns executor policy content; C7 owns snapshot inspection
and archive encoding; C11 owns commands, client profiles and certificate renewal.
C9 uses injected ports and the narrow client, never concrete service or store code. Endpoint verification shares the client's bounded .local host resolver and refuses an unresolved local name with address guidance.

| Surface | Contract |
| --- | --- |
| Inputs | **Delta:** Flags or plain prompts fill `Choices`; the newest applied installer revision fills unset fields. Credentials are private file references. Validate all independently knowable problems together. |
| Review | Show context, cluster identity, namespaces, addresses, images, source registration, controller settings, store, credential paths and every write. Show the policy choices defined in invariant 7. |
| Plan and apply | Resolve inputs, installed revision, target release, user values and identities once. Preview and apply use that same operation; recheck mutable target and ownership facts before writes. Changed facts require a new review. A plan proves only its named reads, never an unperformed enforcement check. Unknown checks stay unknown. There is no saved-plan service. |
| Commands | **Delta:** C11 exposes `install` with `--dry-run` and `--verify`, `upgrade`, `rollback`, `backup`, `backup verify`, `restore`, `unseal`, `secretstore setup`, `secretstore check` and `secret put`. `restore --dry-run` inspects offline; `restore --yes` applies to a fresh cluster and profile. `backup --print-schedule` emits operator-applied YAML; `secretstore setup --backup-only` accepts delegated store authority. There is no uninstall command; the install guide gives native release removal. `secretstore setup` has no `--print`. The in-step command is `secretstore exec`. Verification is read-only and names its profile before probing; an absent selection requires --profile or --context. There is no policy probe or secret-policy sync. |
| Completion | Exit 0 means the requested operation and checks completed or an explicit no-op succeeded. Install has no forge step; exit 3 belongs to `repo add`. Phase events drive plain progress lines and timings, including finish and total. Preserve `upgrade.completed` for upgrades and `rollback.completed` for rollbacks after verified completion. Live schema reads and completion receipts use the authenticated administrator HTTP routes independently of MCP version changes; send each receipt once to the ready server. |
| Saved access | Save a private profile with the server URL, CA, client certificate, SSH endpoint, SSH trust and public installation metadata. Record the administrator's push key as `AdminKey`; every consumer uses that field, and printed commands use its saved path. Successful renewal also removes abandoned digest-named administrator .key.tmp files. Print the exact paths, deploy public key, selected identity and one next action. Readiness always verifies the pinned CA. On a URL host change, a certificate naming the previous host and chaining to that CA only permits bounded waiting; readiness succeeds only with the current host. Untrusted or unrelated certificates refuse immediately. Public metadata contains no credential bytes or readiness verdict. Imported public metadata cannot supply credential paths. |
| Chart | One server replica/PVC, separate pipeline namespace, services, Secrets, scoped permissions, source registration and native controller integration. HTTPS Service port defaults to 8443; servicePort and --service-port select another in-cluster HTTPS port. Review shows the port and changes with an arrow; the named target stays server port 8443 and the selected node port stays independent. Rollback carries a chosen port only to an earlier chart that declares servicePort, else refuses naming the port. Defaults and explicit false/zero/empty choices survive rerun and upgrade. Remove unread values. |
| Maintenance | Results bind cluster/context, namespace, versions, chart revisions, schema, backup and rollback paths. C9 owns backup transfer and encryption. C7 owns database validation and the bounded helper protocol. |

**Delta:** Store rules are static: the server's writer role can write, delete or list keys only
beneath an account (`<mount>/steps/+/*`), never list the steps account index or read
step-secret values; a step's templated policy reads only its own account's subtree. The private delivery listener fetches only with the live verified requesting Pod's identity, never the writer role. Conditioned values exist only under a distinct default-only account, issued only after fresh default-ref proof; the store ACL itself refuses an ordinary account reading that subtree. Unconditioned CI values are written to both account scopes, and revoke deletes all scopes. The broker performs no separate condition check; its terminal unavailable failures produce a durable C8 receipt before refusal, and success supersedes old secret failures. Header and bounded body validation, fresh authentication and the live pipeline-namespace check precede delivery slots: one per Pod, four per run, and source-client-burst divided by three globally (at least one). Capacity returns 503 with Retry-After 1 and creates no receipt; the step client retries that response and proved refused initial dials with one-to-four-second backoff within its deadline and a 120-second total ceiling; lost replies and terminal broker refusals never replay. Step files remain private memory, and the step session is revoked before command execution. A missing value refusal retains its path and administrator put command in plain text and structured output; presence checks return no value bytes, lengths, digests or timing measurements. Only the normal error-free empty-list response proves absence; routing errors and malformed listings refuse the check.
Grants change no store rule. The server creates step accounts through C5.
[C4 store grants](c4-admission-rules-and-plan.md#owned-data-and-public-contract)
owns the single-account selection and complete exact-grant coverage. Store setup
and checks use C9's verified client; store admin credentials never reach the daemon.

## Backup

**Delta:** Complete backups use age with the operator’s backup identity. They contain the
canonical database archive and report, all five installation Secrets and, when authorized, a native bundled-store
Raft snapshot. The installer verifies the live cluster UID and administrator ownership before
reading Secrets or requesting a ten-minute projection for the dedicated `oberth-backup` account.
Its store role has snapshot read and self-revocation only, bound to that account in the server
namespace. Fresh setup provisions the role; explicit `secretstore setup --backup-only` adds it with delegated access or the saved single-share quorum and temporary native listener opt-in, revoking received authority without printing or saving it. The CLI chooses its OTP before generation and syncs a public store/nonce receipt before issuing authority; an uncertain reply or crash blocks the next setup with accessor revocation and generation cancellation instructions. Rejected or unfinished attempts require native cancellation only, with no root-accessor sweep. Confirmed revocation removes the receipt. No retained root session is required. Missing account/role access
fails a bundled-store backup before publication or retention; restore would refuse that archive.
Secrets and store data stream into encryption without plaintext staging. The stream has the configured
C7 size bound plus framing allowance. The writer holds only the public recipient: it hashes every plaintext member and inspects the database and native snapshot streams while encrypting, then rereads the ciphertext digest before publication. An install-time ed25519 key in Secret `oberth-backup-signing`, beside the age recipient the job must use, signs a sidecar manifest binding the archive name, member hashes and the archive digest; the operator profile keeps only its public key. A differing ConfigMap recipient refuses. Rollback leaves ConfigMap `oberth-backup` as written; a schema mismatch fails the job until the next upgrade. `backup verify` decrypts offline with the operator identity.
Publication is a hard link which never overwrites; absent directories and unsupported hard links
refuse. Verify staging identity before publication/cleanup; cleanup authority ends at first unlink.
Dry runs create no archive or cluster work. `--database-only` and pre-upgrade archives explicitly
exclude store data and installation Secrets. External stores remain their operator’s responsibility.
Restore review first requires a valid signature from the profile's public key or an independently saved `--sha256` digest, then checks age authentication through EOF, database integrity and complete inventory,
without cluster calls or restored files. Offline review selects the archive's recorded layout from the migration catalog, refuses unknown or newer schemas and never migrates it. `restore --yes` requires a release with matching schema/protocol, fresh cluster, explicit URL, unused namespace, new profile and separately saved administrator/unseal material; it preserves all five Secrets and operator values, applies database and native store state while the server is stopped, then starts it. Occupied targets always refuse; explicit approval never replaces them.
`backup --directory --keep N` verifies each signed manifest's full flag, archive name and installation ID (its backup signing public key) before counting or pruning (1–1000, default seven). It retains the current archive even after clock reversal; `--database-only` refuses `--directory` and `--keep`. Another installation's signed full archives refuse the directory unless --allow-shared-directory is explicit; shared retention prunes only this installation's verified full archives. The new archive's signed manifest must exist and verify before pruning. `--print-schedule` emits a namespaced Role and RoleBinding and a Restricted CronJob for the server namespace; the chart owns the ServiceAccount. `backup --in-cluster` uses only that account, a public ConfigMap and a TokenReviewed snapshot endpoint, never a profile. Only operator-applied YAML schedules it. Inside the Job, 503 responses get six bounded attempts with 1–16 second backoff; its native backoffLimit is two. Status reads the named CronJob to show a missed run and its last successful time. Decrypted restore data lives in unlinked files in a private directory. Keep age, administrator and unseal identities separately, outside the archive. The database archive also carries the server's forge host pins kept beside the database, bound by its manifest; restore writes them back. With an installed profile, `--print-schedule` reads the release history once and pins the running server image by digest. It carries history and optional issue export explicitly and refuses options it cannot represent. Before deleting anything, retention checks the signed digest against the current bytes of every copy it will keep. A mismatch stops pruning and keeps the new archive. Manual [portable backups](../releases/v0.30.88.md#portable-recovery) use a passphrase to protect ordered issue imports and authorized workflow values. The operator supplies separate store read authority. Restore rechecks empty matching grants under the repository lock before writing values. Portable restore never grants access or applies installation state.

## Installation answers and shared resources

**Delta:** The server namespace and SSH/HTTPS node ports are installation answers,
not fixed chart names: `--namespace`, `--pipeline-namespace`,
`--ssh-node-port` and `--https-node-port` select them. Every namespace-derived
value follows the chosen server namespace. Server and pipeline namespaces
differ; both roles refuse `default` and names beginning `kube-`.
Review shows both ports and checks the cluster's
allocation rules and existing holders before writes; a conflict names its holder
and asks for another port in interactive use.

**Delta:** An installation marks only namespaces it creates and never updates an existing
namespace. Namespace role and holder checks read the native releases, including
their installed namespace, stored manifest and recorded answers; marks alone are
not proof. A namespace rendered by any chart's release is held, regardless of
chart identity. Refuse a namespace held in either role by another release.
An existing installation keeps its recorded pipeline namespace. During apply,
before the first cluster write, save namespace and port answers so an interrupted install
can resume. Explicit answers may replace that record only when no release revision
exists; a pending or deployed revision must agree with its recorded answers.

**Delta:** Existing workflow resource definitions are borrowed, never adopted, owned or
included in the installation's deletion reach. A partial or incompatible borrowed
set refuses before writes. Compatibility requires every resource kind and template
form the product submits to survive unchanged: Workflow, CronWorkflow,
WorkflowTemplate, ClusterWorkflowTemplate and task results, including container,
script, containerSet, resource and suspend leaves, inline DAG and inline steps,
source artifacts and outputs. Samples cover every admitted leaf form,
controller-written status and a paused schedule at their native write paths.
Check native group, scope and served/storage versions as well as payload
preservation. Owned
definitions keep their normal chart update path; the chart recreates missing
definitions it owns. The install guide warns that deleting the release that owns
shared definitions removes every installation's runs.

## Native release history

**Delta:** A foreign release revision is an ordinary native revision. Its real
number, status, version and manifest govern version checks, apply and deletion:
objects absent from the reviewed chart are removed as by the native release tool.
It is neither local nor verified; its values are never read. User choices come
from the newest applied installer revision, with new defaults below those choices
and explicit answers. Approval binds the foreign revision numbers. There is no
substituted baseline and no skipped downgrade check.

A stale operation record is superseded by the next upgrade. An interrupted apply
over a foreign deployed revision can be repaired by the reviewed re-apply.
Rollback refuses only when a foreign revision is newer than its recorded target.
Upgrade accepts verified releases only; `--chart` belongs to install. Native
history retention can prune every installer revision; that refusal states the
limit and a usable remedy rather than inventing installation history.

Release inputs follow [Release verification](#invariants); completion follows
the Completion contract above.

## Allowed dependencies

[dependencies.json](dependencies.json) gives exact imports. Installer uses the
narrow administration client, shared runtime values, name validation, bounded
configuration readers and C7's snapshot and bounded helper protocol. It imports
no service, wiring, native executor, source implementation or concrete Store.
`internal/setuptui` asks, reviews and displays engine progress. C11 composes ports.

## Invariants

1. **Read before approval.** Plan, dry-run and verification make no cluster,
   identity, policy, client-profile or credential writes. Temporary local files
   are private and cleaned. Return independent offenders together, with their
   remedies.
2. **Exact target.** Every child command and SDK call uses the selected context
   and verified cluster identity. Never change current-context or the user's
   kubeconfig. Private merged copies have owner-only permissions, cancellation
   cleanup and conservative recovery. There is no cluster-type trust bypass. Enter selects a shown single-context default; multiple contexts require an explicit choice. A URL derived from a loopback API host requires a reachable URL prompt or --url. Choice markers record explicit input; saved origins remain sparse across reruns and upgrades. Rollback restores source provenance and replaces current settings with the recorded source settings and source chart defaults. Generated chart inputs use only the target schema's declared keys.
3. **Current identities.** Clear private buffers and require explicit rotation
   review. Keep server, SSH, audit and store identities across
   reruns and upgrades. Added names preserve the served certificate's names;
   removing a name refuses while the leaf still carries it. CA rotation explicitly
   updates source and client trust. The installation CA is ECDSA P-256; every
   certificate a browser can meet is signed by that CA. Client and SSH keys
   may be Ed25519. Missing identities refuse before writes.
4. **Credential custody.** Choose a safe owner-only sink outside checkouts before
   generation; unattended installs require a new owner-only file. Refuse links
   and unsafe existing files. Save credentials before
   the next operation can lose them, and keep them after partial failure. Private
   client keys stay on the user's machine; installation keys live in Secrets
   that install creates and the chart references. Keys never enter chart values,
   output, timings or diagnostics. The daemon has no store policy-write authority.
5. **Install administrator.** Install generates the admin key pair locally and
   gives the server only its public key in one Secret read at startup. Use
   [C2's InstallAdmin contract](c2-service-actions-and-history.md#administrator-only-actions).
   Each completed apply rotates the administrator key and CA-signed certificate; keep each backup's matching administrator key offline before rotation.
   Publish the synced profile before replacing its public-key Secret; server startup atomically revokes the old SPKI and push key with an audit record. Rollback keeps current administrator authority and restarts the source release if a handoff changed the key before chart application. An interrupted source rollback resumes at or above the reserved target revision only with installer ownership and its exact rollback ID; review gives the rerun procedure.
   Pending handoff retains the previous owner's key path through authenticated replacement readiness and resumes the staged key. Git pack commands use the retained CA-verified old identity until that readiness publishes the active profile and repoints the helper, before later completion callbacks. A refusal of that selected predecessor explains the unfinished upgrade; an in-flight command also rereads its bound profile to detect completed rotation, while an unrelated wrong key retains its identity refusal. Upgrade source reads and backup transfer try the staged identity, then its retained CA-verified predecessor on an authority refusal; dry-run leaves the handoff pending. Prune earlier files after readiness and successful Git-helper repair without a timed grace; ready-target completion finishes this handoff with the persisted current profile before recording success, without another rotation, chart apply or backup change. A CLI log follower reloads its profile and reconnects once on change or authentication refusal, preserving its cursor. Failed reconnection says to rerun.
   Target and key ownership are verified before writes. Later administration uses the authenticated unscoped-admin API.
   External-store setup retains its separate operator authority; bundled-store custody follows [Backup](#backup).
   Only the selected profile holding an existing installation's
   administrator key may update it; any other install into that namespace
   refuses before any write.
6. **Secret authority.** Setup writes the static writer and step rules with exact
   account/namespace/audience bindings and validated names. A step reads only its
   own account's secrets. Admin credentials go only to the verified store Pod.
   Ordinary upgrades and grant changes need no store admin token or policy sync.
   Server CA and projected-token files may be symlinks to non-empty regular files
   within their size limits. Missing, empty, oversized or non-regular targets
   refuse. Replacing a projected-volume link is supported rotation, not a reason
   to reuse stale bytes; this does not relax custody of generated client keys.
7. **Delta:** **Defaults and review.** Baseline Pod defaults and run egress policy are on.
   Pod defaults drop capabilities, disable privilege escalation and use RuntimeDefault seccomp.
   New pipeline namespaces enforce Pod Security `baseline`; new server namespaces enforce `restricted`.
   Existing namespaces keep their labels. Review pairs server/pipeline namespaces with their labels.
   Run egress opens internet destinations and excludes link-local, RFC1918, CGNAT, IPv6 ULA,
   node/API addresses and discovered or operator-supplied cluster Pod/Service CIDRs.
   Exceptions admit DNS UDP/TCP 53, the API Service and backends on their exact TCP ports,
   same-run-namespace Pods, server ports derived from Services and the real bundled-store labels. Bundled-store ingress admits only namespace-scoped server, run and labelled backup Pods on TCP 8200, and store peers on TCP 8200/8201; external-store mode emits none. Unseal, restore and maintenance use API port forwarding. One upgrade Review line names the policy; adding it does not roll the store. Backup schedules carry app.kubernetes.io/name=oberth-backup; planning and apply refuse unlabelled schedules or unfinished backup Jobs until the operator reapplies the schedule and finishes older Jobs.
   Extra CIDR/port/TCP-or-UDP exceptions are explicit. Internet access may be narrowed to them.
   The installer binds discovered network facts to review and rechecks before writes.
   Saved egress=true uses these rules; review shows old -> new rules before upgrade confirmation.
   Install and upgrade both accept --no-egress; no run egress policy remains when it is selected.
   Image pulls use the node network. Enforcement requires a NetworkPolicy-capable plugin;
   install does not claim proof or run a policy probe.
8. **Delta:** **Bound calls.** Planning and verification have a two-minute total budget.
   Every blocking command, read and status poll inherits cancellation and its advertised deadline.
   Apply announces a ten-minute readiness wait; ten-second attempts retry unavailable or other-version servers. Expiry names a last version mismatch.
   Permanent authority or trust failures stop immediately; classify transient retries, preserve causes and join owned work, including verifier dial callbacks.
9. **Delta:** **Native configuration.** Keep server and pipeline namespaces and identities
   distinct. Managed controllers get reviewed settings; external controllers are
   verify-only with actionable corrections. Argo's global run parallelism derives from frozen --run-sizing: allocatable minus other/maintenance and rendered control requests, divided by summed typical concurrent Pod requests; without sizing it falls back to 4.
   An explicit --parallel is an exact native override, including zero for unlimited; null restores automatic sizing. One validated sizing input and one Review line preserve the nullable override across upgrades. The derived effectiveParallel is regenerated on every render and never replaces that choice. When the effective CPU-sized cap exceeds sourceDelivery.concurrentRuns, one bounded Review line states source delivery is sized below the run cap. The cap is controller configuration only; cap-only changes leave
   server and store Pod templates unchanged. The pinned controller reloads the cap. No additional run cap, runtime CPU feedback, queue or workload
   resource rewriting. Frozen-evidence offline advice never changes the native cap; missing qualification yields no recommendation. Aggregate quotas remain opt-in. Pipeline containers default only ephemeral-storage requests to 1Gi; larger explicit requests remain valid without limits. Opted-in namespace policy owns its reviewed requests/limits. Nonpreempting run classes default to release 30000 > promotion 20000 > qualification 10000 > lint 0; unspecified runs use lint and authored templates choose higher tiers. Host kubelet and containerd settings are validated and documented, never written. Dry-run review shows the scratch defaults, Workflow TTL/Pod GC and each actual run priority value, including removed classes. Install/upgrade review refuses control requests below existing CPU/memory floors or limits, or sizing with no CPU for a typical run. Historical backup/deletion reads preserve saved values; rollback drops fields undeclared by its target chart. Omitted policy maps preserve saved choices; selected namespace/default maps replace saved entries, and explicit null resets entries to chart defaults. Advice requires every measured phase to fit declared per-namespace worst demands and quotas. Argo `failedPodRestart` is on with `maxRestarts: 1`. Control Pods retain measured CPU/memory defaults; explicit native resource choices are reviewed and preserved. Only store memory is capped by default. Resource changes require drained component-by-component qualification, manual profile unseal after store restart and exact prior-value rollback. The three control Pods use an installation-scoped PriorityClass of 1000000 with preemptionPolicy Never, above ordinary CI and below system priorities; it is not a global default. Derived control priority values require that the target chart defines its PriorityClass template, including rollback targets. A pipeline-namespace PriorityClass-scoped ResourceQuota refuses CI Pods using that control class.
   Chart roles follow component contracts: no Workflow deletion, no secret-approval
   mirror and no arbitrary exec in the server namespace. The server may create
   and delete step service accounts only in the pipeline namespace.
   C5 owns the task-result Role and admission policy; C9 renders and tests them.
   Policy expressions guard optional fields with `has(...)`; a plain Pod UPDATE
   without `subResource` is admitted. Retain source TokenReview and schedule rights.
   Argo's default background deletion keeps dependent Pods behind the Workflow finalizer. Before Helm removal a scoped pre-delete hook removes only this installation's archive guards, including Cron child inheritance; it uses 50 QPS/burst 100, a ten-minute helper budget and an eleven-minute Job deadline, tested with 500 Workflows. Rollback releases them before the earlier chart and again after readiness; other finalizers remain. Review states the one-time backfill cap of 64 MiB per finished run and advises preserving logs before removal or rollback. Controller workflowDefaults supply secondsAfterSuccess=300 and secondsAfterCompletion=86400, retaining failed/errored runs for 24 hours and the one-hour resume margin. No default podGC is needed; C5 deletes owned Pods after archive handoff independently of Workflow TTL, including Pending Pods. C5 fences authored Pod GC behind its archive handoff; the existing 24-hour collection deadline bounds incomplete evidence.
   Each installation's controller runs with an instance ID equal to the server
   namespace name. C5 and C10 label their native submissions with that ID, so a
   cluster-wide default controller never acts on this installation's runs.
   The admitted spec freezes native defaults before C10 records a scheduled child;
   subsequent operator changes still require C10's exact spec check.
10. **Release verification.** Follow C13's
    [key-only release trust](c13-own-pipelines.md#release-trust). Before writes,
    verify chart and images against the
    signed `SHA256SUMS` and `release.json`; online, offline and mirrored inputs
    share trust. `--release-dir` accepts the release download layout, including
    a version-named child directory; rollback and recorded repair use these
    same verified offline inputs. A local-chart override is visibly unverified.
    Pin image refs, schema and audit domain; user values cannot replace
    them or their parent keys. Merge new defaults below stored choices and explicit
    overrides, preserving false/zero/empty. Unknown keys refuse. Schema, render and
    ownership checks precede dependency writes; preview uses apply's arguments.
11. **Source-ready apply.** The CA exists before render; source registration is
    part of the same apply with the verified paired plugin digest and endpoint.
    Controller changes roll out the effective executor image index. Digest-pinned
    executor images default to `IfNotPresent`; explicit policies remain explicit.
    The chart refuses server `/tmp` emptyDir below 1856 MiB: two 544 MiB archives,
    512 MiB pack and 256 MiB reserve. Render and check the same quantity, including
    equivalent units, missing values and invalid quantities. Default is 2 GiB.
12. **Maintenance and recovery.** Upgrade shows in-flight runs and does not wait
    for idle. Keep recorded installer settings, review a failed revision and write the
    target-bound rollback record before changes. Bundled-store sources at or below v0.30.21 refuse with “Upgrade source is older than v0.30.22.”; install fresh and restore a full backup with the install guide's existing commands. No writer-policy migration runs. Keep unauthenticated generate-root endpoints disabled; saved-share backup setup enables them only briefly, with restart/unseal before setup and again after restoring the listener flag to true.
    Require a backup or explicit no-backup choice; `--yes` and chart rollback do
    not prove database recoverability. Rollback to a release with the same
    database schema works; rollback across a schema change refuses in plain words
    before anything is changed. The refusal names the full-backup restore recipe and says the automatic database-only archive is not a full installation backup. Database default bound is 1 GiB, hard maximum
    4 GiB, with framing/extraction bounds and staging-space checks.

After a reboot, the operator opens the secret store by hand with `oberth unseal`.
There is no automatic unseal. Upgrade review explains that a restarted sealed store needs `oberth unseal`, then the upgrade is repeated. Preserve the private recovery file after failures.

The `waiters wake` walk fills global parallelism and any authored Argo semaphore,
cancels one running step and lets another fail. Every waiting run must start within
one minute without a controller restart. If the pinned controller loses waiters,
install pins a version that wakes them or configures native resync to retry them.
The controller, executor and Go module pin upstream Argo v4.0.16 (#16642/#16567, #17304 releases every holder on workflow cleanup). Oberth adds no lock implementation.

## Inspections

| Requirement | Inspection |
| --- | --- |
| [REQ-C9-001](REQUIREMENTS.md#req-c9-001) | `TestResumablePrivateEnrollmentContract` (contract_test) |
| [REQ-C9-003](REQUIREMENTS.md#req-c9-003) | `TestReviewedUpgradeStateContract` (contract_test) |
| [REQ-C9-004](REQUIREMENTS.md#req-c9-004) | `TestBackupIsAgeAndDryRunCreatesNoFiles` (contract_test) |
| [REQ-C9-009](REQUIREMENTS.md#req-c9-009) | `TestVerifiedInstallationTlsContract` (contract_test) |
| [REQ-C9-022](REQUIREMENTS.md#req-c9-022) | `TestExactSecretStoreAuthorityContract` (contract_test) |
| [REQ-C9-027](REQUIREMENTS.md#req-c9-027) | `TestPrivateBoundedSecretDeliveryContract` (contract_test) |
| [REQ-C9-038](REQUIREMENTS.md#req-c9-038) | `TestVerifiedReleaseInstallationContract` (contract_test) |
| [REQ-C9-052](REQUIREMENTS.md#req-c9-052) | `install` (walk_step) |
| [REQ-C9-053](REQUIREMENTS.md#req-c9-053) | `TestOptionalPolicyRequestFieldsContract` (contract_test) |
| [REQ-C9-054](REQUIREMENTS.md#req-c9-054) | `install` (walk_step) |

These inspections are obligations, not claims of completed execution.
`TestResumablePrivateEnrollmentContract` must cover the administrator-key
restriction in invariant 5 as well as interrupted enrollment.
`TestVerifiedReleaseInstallationContract` must cover the complete release-input
and key-only trust contract in invariant 10, including offline rollback and
recorded repair. Both named tests must check their full requirement sentences.
The install walk puts two releases beside one another, repeats an interrupted
first install, checks namespace roles from unmarked release history and borrows
each supported definition/template form without payload loss. It removes only
the new release by the documented procedure and checks the other installation and
shared definitions remain. Upgrade walks use genuinely signed releases, exercise
foreign and pruned history, and repeat rollback and repair without network access.
The install walk also uses a cluster-wide default controller, checks that only
the installation's controller acts on each run and scheduled child, recreates
missing owned definitions, and refuses a second profile without the target's
administrator key before any write.
`TestChartDefaults` checks floor/egress on, global cap 4, paired
plugin registration and one failed-Pod restart. The policy test sends a plain Pod
UPDATE without subResource; the push walk checks finished Pods carry
`workflows.argoproj.io/completed=true` and controller logs have no admission refusals.
`TestSourceScratchFloor` covers equivalent quantities, invalid input and the floor.
`TestStepPodsCanReachServerGitSSH` checks the explicit step-to-server Pod selector
and TCP 2222 rule in default and custom release namespaces.
**Delta:** Install checks saved access, trust, explicit paths, declared image commands and a
real source-consuming run. Upgrade checks preserved settings and the rollback
record. `TestBackupIsAgeAndDryRunCreatesNoFiles` decrypts the produced archive,
checks its complete snapshot and matching report through C7's Inspector, and
proves that a dry run writes no file. This backup production test must also
check the database-only exclusion warning and secret-name-list guidance; complete backups must include store data and installation Secrets and pass offline restore review. It is
not a shipped offline inspection surface. Internal replacement-port tests
do not prove installation recovery. The walk proves manual unseal after store
restart, templated step isolation, restart adoption and `waiters wake`; a plan or
template check alone cannot prove those live facts.

## Retired terms

**Delta:** Identity migration and version fallbacks yield to current explicit
identities. Store policy sync and the policy probe are absent. Native global
parallelism is the only run cap.

The store SDK exports its bounded regular-target reader for configured server
mounts. File refusals retain their field and safe state; trust refusals retain the
store's public reason with the CA field, without bytes or private causes.

### Fix and resume

Protocol 3 requires a matching server and helper: upgrades carry matching live holds in their Pods and report the count; claims, generations and absolute deadlines remain. Hold clocks continue during server downtime; deadlines are not extended. Before a protocol change or rollback, release old holds or wait for their TTL; mismatched holds are invisible and fail natively at expiry, and changed sealed specs refuse resume. Protocol 2's Pod-replacement path added Pod delete; this is separate from the current conditional exec grant. Argo retry is pinned to v4.0.16. Before downgrading, cancel non-terminal resumed runs or wait for them to finish. An earlier server fails the successor record closed but can orphan its relabelled Workflow; remove oberth.ci/run-record by hand if needed. Rollback review flags the v0.30.19 schedule admission boundary: pause affected schedules, finish or cancel and collect every child, then remove their declarations and verify parent removal before downgrade; recreate schedules with the restored release before resuming. Rollback review requires retaining a verified v0.30.19+ recovery CLI for v0.30.19 signed backups and preserving the pre-upgrade backup; origin refusals advise restoring with the same or a newer release. Schema 9 adds metadata-only assist cycles; patch bytes never enter database backups. Residual: a server defect can delete any Pod in the pipeline namespace within its existing native execution authority.

This release enables held-step assist. Load the originating server's
skill again when its version changes; cached valid tool calls cannot detect stale prose.
Finish or abandon live holds before paired-helper changes; restart never redispatches a fix.
Only a verified live held Pod permits overlay reconstruction; otherwise bytes are unavailable.
The person reviews one combined patch before its one commit and fresh unassisted pushed run.
Only the compiled release gate enables assist; skill changes cannot toggle it or waive native qualification.

The release's single assist gate adds `create` on core `pods/exec` only for the server namespace's
`oberth` ServiceAccount in the pipeline namespace; disabled releases grant the server no exec permission.
The controller always has pipeline `pods/exec` create for cancellation, deadlines and sidecar stops. See
the [permission model](../security.md#keys-recovery-and-trust).

`rollback --force-downgrade-without-grant-check` is an emergency exception for
crossing the v0.30.28 delegation boundary after a refused, no-route or DNS dial
failure reading grants and three such metadata failures over at least 30 seconds
with backoff. Timeouts, any HTTP response, cancellation and other errors refuse;
the default remains fail-closed. Recheck the full outage window before
writes and print both grant inventory commands and the exact per-row revoke
command forms before proceeding. After rollback, use a v0.30.28+ client/server
to revoke every surviving release-rerun and release-identity delegation before
another downgrade. `TestRollbackGrantOverrideRequiresUnreadableServer` and
`TestRollbackCommandOfflineGrantOverridePrintsRecovery` inspect the exception.
