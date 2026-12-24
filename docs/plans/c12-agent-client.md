# C12: Agent client

## Purpose

C12 is `agent/`: a shared instruction file, a POSIX verified fetcher and optional
host plugins connecting an agent to the public CLI and MCP contract. It guides
install, repository setup, push, wait, inspect, promote and release. Admission,
authority, profiles, execution
and credential policy belong to their component owners.

## Owned data and public contract

**Delta:** `agent/skills/oberth/SKILL.md` contains bootstrap guidance in fewer
than 100 lines and points to the server-owned versioned oberth-ci skill. `agent/skills/oberth/fetch-oberth` verifies and installs the CLI.
C13's [release trust](c13-own-pipelines.md#release-trust) owns the canonical key
and provisioning. The standalone fetcher embeds a generated copy and its hash
because it runs before a checkout exists.
`make check` runs C12's fetch contract, which proves the canonical key, embedded
key and hash agree.

The optional plugin under `agent/` supplies the run box and shared skill through
host manifests. It adds no CA trust edit, deploy-key upload or credential store.
C11 owns profiles, keys,
the current-profile link, invitations, repository binding and renewal. C1 embeds the versioned oberth-ci skill, manifest and exact resource reader; C12 owns
its wording. Short discovery instructions name its URI, host floor and four evidence/consent/display invariants.

| Work | Public path |
| --- | --- |
| Install | Fetch a verified CLI when needed; show `oberth install --dry-run` whole, then apply with `--yes` after approval. Plain prompts end with a review screen. Preserve the chosen context and print the result and next action unchanged. |
| Connect | `oberth join <invitation-file>` prints the absolute executable and `mcp --profile <uplink-profile>` registration argv. Register exactly that line. The host does not need the installation CA or credential paths. |
| Repository | `oberth repo add <forge URL>` registers, verifies the forge's deploy key and binds the checkout. The person adds the printed deploy key at the forge. Use `oberth init` when needed, get approval for the commit and push the reviewed commit with `-o oberth.run=1`. |
| Recovery | After reboot, run `oberth unseal` without arguments; the selected profile supplies the private recovery path. Never read or print its contents. |
| Observation | Paste the bridge's display block or `oberth run list` / `oberth run get <run>` output verbatim. Show event timestamps with an explicit UTC offset. The web link supplies a live screen. |

**Delta:** `oberth mcp` is the authenticated model-tool connection; optional
display plugins read public CLI JSON. The bridge also advertises Codex's
status-line entrypoint on `run_list`, serving `ui://oberth/runs` locally. It reads
`run_list(limit: 3)` as the selected joined uplink and caches results and public
refusals for 15 seconds. Only a host read starts a stale refresh; pending reads
coalesce. Reads answer with a tree or placeholder within one second; EOF cancels
refreshes. C12 owns this display and its Go renderer in
`internal/client/bridge_statusline.go`, the second implementation of the run-box
cells in `agent/hooks/model.ts`; changes to those cells check both renderers.
C11 owns the stdio bridge and its pinned installation transport. Registration explicitly
selects a joined uplink profile; without that flag only the checkout's local
uplink binding selects credentials. Missing selection, admin profiles and
unclassified profiles refuse before credential loading, stdin or network use,
with a join-first remedy. Install asks the person to join an uplink. The host's
system trust and settings do not change.

### Run box

**Delta:** The optional box shows up to `runs` recent runs (three when unset or blank,
none at 0) while a listed run is active or finished in the last ten minutes of
the server's clock that the run list carries. Each
run is one line under a header: id, repository and ref in short forms, status word,
authoritative plan counts, duration (unknown until a recorded start), age and a failed run's step name,
measured in terminal cells. Native reasons use the existing last position in every state and stay whole;
metadata gives way first. `/oberth-runs` keeps the same rows and whole reasons.
Below the physical minimum the existing text row may wrap; no outer renderer cuts its reason.
The box and bridge footer use one time per render and each profile's clock for live duration;
terminal duration is frozen from recorded start and finish, with inconsistent clocks unknown.
An explicitly selected workflow's filename appears in the existing box message, list reason
and bridge footer, even for a passing run. No new column or header changes the layout.
Host Tasks supply completion notices. The box and `/oberth-runs`
read only public `run list --json`, through the absolute verified
executable (its option, by default the fetcher's install in the user bin directory),
never a checkout executable or a PATH lookup. The plugin reads with the agent's joined
uplink profile, selected by its option, `OBERTH_PROFILE` or the checkout's joined uplink
binding. The selected value accepts one joined profile or up to 32 comma-separated
names; reads merge newest first, deduplicate run IDs and apply one total row limit.
Each profile list keeps its server-clock offset even without rows. Failed profile
reads hide that profile's stale rows while healthy profiles remain visible. The box and
table name unreadable profiles. The table keeps the CLI's refusal up to 80 characters,
otherwise the bounded reason and remedy; failed reads alone never say `No runs.`.
Multi-profile prompt notices wrap whole. A single-profile failure uses one short prompt
line without a full-width frame, hidden only when its whole reason cannot fit the row.
Without a selection it explains setup once and stays hidden.
It registers no model tools: they would share the bridge's server name, and the bridge serves the model. It reads no credential paths, server state or cluster API.

Resumed and assisted runs are never evidence, so their rows say so, passed included,
and such a pass is grey, as cancelled rows, never green. The box keeps `✓ passed` and
C2's `resumed; not evidence` or `assisted; not evidence` whole after it: the names
give way first, then AGE, TIME and STEPS, then the names go; below about 42 body cells
a line is cut. `/oberth-runs` leads the reason column with it under the same rule,
and the Codex footer gives it a cell of its own after the run. A contract test binds
the words of all three, the web page and C2.

One nonoverlapping list round reads at session start, every 15 seconds while enabled and on explicit refresh.
Each automatic round reads at most 32 profiles. Overlaps share the pending read. No panel Tasks, pins, watches or completion toasts remain.
Session start does not await the first refresh; session end retires the timer and pending presentation.
After clear/resume, the next prompt, command or prompt render re-arms one timer within a cadence,
without session.start. Pending commands settle once; old rounds cannot publish or expand across
that boundary, and resumed reads share any pending round. A real exit stays stopped.
Runs=0 performs no automatic reads. Profile setup and failed reads retain their whole reasons.

Plugin packaging follows C13's [guard naming policy](c13-own-pipelines.md#check-tooling).
The bootstrap stays shared. Server skills/list and skills/get return one complete manifest
with verbatim frontmatter, build version, every file URI/hash/size and zero discovery TTL.
The addresses start with skill://oberth/oberth-ci/ and hold no version, so a session keeps them
through upgrades; digests and the version in the text name the release.
Exact embedded-file resources/read serves the running version's bytes with public scope;
no directory reader or filesystem traversal exists. Approval is scoped to origin and manifest;
reading resources does not activate a skill. Every other skill address is refused with the one to
read; an integrity mismatch requires rediscovery and approval. Load the skill once per session and
again when the server version changes; already-loaded event-loop prose can remain valid syntax
while becoming stale semantics. Each result names the server version. When it changes, the bridge
sends one notifications/tools/list_changed: plain to a host that initialized, otherwise on the
host's subscriptions/listen stream. The bridge answers that request itself, for this kind only, and
keeps one stream per host; a newer one ends the older. A start while the server restarts waits as
any later call does, up to 75 seconds.

### Push and wait

The server-owned oberth-ci skill carries two independent observation phases per exact receipt run.
With a channel, start no wait: its notices carry holds, their results and the end of the run. Otherwise keep until:finished active throughout, and attach until:held for assistance-enabled runs; rearm with after_task before handling notices.
Initial holds include retained pre-attachment history and saved live holds. Drain pages at terminal; incomplete history never certifies holds_drained.
Tasks/get retains handles across restart, wakes on stored changes or the wait deadline, and rechecks temporarily blocked holds each second. Declining inspection never ends finished coverage.
No global event cursor, event-ID set, pre-push snapshot or promotion-triggered restart remains. Parked pushes have no run; request CI with oberth.run=1.
Explicit event/issue browsing retains events_wait, whose deadline ends waiting rather than ID-page eligibility.

Read a finished run; if cancelled, show who cancelled and stop without fixing code or rerunning. Otherwise follow the server's next action and use its typed retry hint to diagnose the failure. A rerun hint permits an unchanged
retry when the server advises it. For none, read the failed step's logs and retry_hint.detail; fix a shown code fault and commit/push with consent, or show the reason, detail and log lines to the person and stop. Held-step assistance is enabled for eligible branch runs by default. On run.held, list and fix in the held step,
explicitly rerun its generation and repeat. Read the complete combined patch at the last hold,
confirm its final digest, show it to the person and make one commit for fresh unassisted CI. Commands
run with the step identity and mounts and may change files and downstream
outputs; the help says so. Never replay an exec after an uncertain reply.
Native results are authoritative; the original code is best-effort diagnostic
text. Eligibility excludes declared and resolved secret routes, without
certifying image contents, fetched values or readable shared state. Promote
only a passing run for the exact commit with neither an audited inspection exec
nor an armed attempt without a succeeded native result. Merely
requesting assist leaves evidence ordinary; a command audit marks the run before
dispatch, even if that dispatch fails. Finish also marks a run when any sealed armed step did not succeed, including a
missing native result. Armed steps that all succeeded stay ordinary unless
inspected. List and release do not themselves mark it.
Server counts are authoritative.
`object_sha` names the accepted object; `commit_sha` names the tested commit.
A lost mutation reply requires reading durable state before another action.

## Allowed dependencies

C12 has no server imports. [dependencies.json](dependencies.json) grants only
its test permissions. The instruction file and POSIX script call the public CLI,
Git and signature/digest tools. Optional host hooks use the same public CLI JSON,
the checkout's joined uplink key in its Git configuration, and the host's state,
clock and rendering APIs. They read no server database,
credential files or Pod environment.

## Invariants and budgets

1. MCP registration names the absolute verified CLI, never a bare executable name
   or project file. No C12 display code spawns a CLI from the current directory.
2. Fetch bounds VERSION at 128 bytes, checksum manifest at 8192 bytes and binary
   at 512 MiB while receiving. Verify the pinned public-key hash and signature
   bundle under C13's [key-only release trust](c13-own-pipelines.md#release-trust),
   safe version/artifact names and matching binary digest before publication.
   Serialize by destination, stage beside the executable and rename atomically;
   a failed update preserves the working executable and removes partial bytes.
3. Secrets, invitations and recovery material enter commands by private-file path;
   the agent never reads or prints them. Reuse approval for the same action. Show
   the concrete target and changes before an unapproved install, commit, push,
   promotion or release. Do not change global Git/SSH configuration or run server
   Pod commands. Report observed facts only.
4. Run results (`run_get`, `run_wait`, `commit_wait`, and `run_list` as its table) carry the
   server JSON followed by C11's rendered display block on its own line, both as text
   content: a host given structured content shows the model only that, so the bridge
   lists no output schemas. Status and event pages carry their JSON alone. Paste the
   block verbatim with whole reasons and separate native detail. Strip terminal
   controls and format marks; do not infer an error class from prose or clip text.
5. The bridge maps request-scoped
   keepalives to protocol progress for requests with a progress
   token. Hosts with smaller tool timeouts pass a smaller `timeout_s`. A long
   event wait cannot block run reads; cancellation ends observation only.
6. Bootstrap names existing commands and is read whole in fewer than 100 lines.
   Server skill examples bind registered tools, typed arguments and actual retry mode. The first-run review adds one command
   and one flag to the person's path; C13's command and flag ceilings apply.

## Inspections

| Requirement | Inspection |
| --- | --- |
| [REQ-C12-001](REQUIREMENTS.md#req-c12-001) | `TestAgentRegistrationContract` (contract_test) |
| [REQ-C12-003](REQUIREMENTS.md#req-c12-003) | `TestAtomicCliInstallationContract` (contract_test) |
| [REQ-C12-007](REQUIREMENTS.md#req-c12-007) | `ux-gate` (walk_step) |
| [REQ-C12-008](REQUIREMENTS.md#req-c12-008) | `ux-gate` (walk_step); `TestRunBoxContract` (contract companion) |

`TestAtomicCliInstallationContract` must cover invariant 2's key-only release
verification as well as serialized, atomic installation and preservation of
the working executable on failure.

The plugin contract check binds every CLI command, flag and JSON field to the
public catalogue and DTOs and refuses credential/home paths. Rendering remains
a manual host-runtime gate; rendered trees also check the supported host's prop names,
with the exact command beside the rendering tests;
the build image has no host JavaScript runtime. The UX walk checks active,
finished, unreachable and watched states, unwrapped lines, profile selection, idle
and active call counts, nonblocking startup and a single completion notice.

`TestAgentRegistrationContract` checks command/tool names, registration rules
and the instruction line count. Fetch tests refuse a changed key, signature,
manifest or binary, serialize updates and preserve the working executable on
failure. Agent-owned tests check the instruction file's absolute/verified
registration rule and the fetcher's publication. C11 separately checks its printed registration,
profile selection, pinned transport and bridge display. The walk
executes the guidance through install review, join, repo binding, a real source
push, wait, promotion and release, without host trust changes.

### Fix and resume

Follow the server's next action after each failure. With consent, fix and commit
for an advised push. The default is a full run with `oberth.run=1`. Use
`oberth.resume=1` when the server recommends it based on saved step time. A
parked push followed by `run_resume` requires an explicit `run_resume` next
action. Keep the finished observation. After a resumed pass, use `run_rerun`
once with consent. Promote only the passing unassisted run. The run box keeps
its existing status, reason and grey other kind.

Only unresolved fresh-run consent after a resumed pass uses run_next. Its form returns an exact R2/F decision and never submits work; explicit later run_rerun owns admission. Already-given exact consent skips the form.
Live held-step assistance is enabled for eligible branch runs by default under the assist and secret-route
guards. Keep the same run and Pod. For a committed fix, push without a run, then resume with the commit.
Read the complete combined patch with run_patch at the last hold before final resume, preserving
all digest-bound pages. Confirm the final patch_digest and apply/verify at base_commit C.
The person reviews the complete patch before ONE fix commit; push with oberth.run=1 for RF.
A green run with assist available but unused promotes directly. Only RF's unassisted exact-commit pass can promote. assist_count counts
attempted interventions, including no-exec resume and unknown dispatch. Revert binary changes
before release. Never print secrets, credential files or the environment during assistance.
Only current hold-exec authority permits patch reads; bytes may be unavailable after collection
or restart. No observer, form or patch read starts work. The server skill owns these instructions;
the setup skill names the flow and loads the complete manifest before CI.

Unknown tools and malformed calls book no lease. A well-formed call refused later may book one.
If a lease gets HTTP 401 before dispatch, the bridge rebooks and sends the call
once more. A child booking refused because its root expired can replace the root
and try the child once more. A lost or refused tool reply does not trigger lease
rebooking.

The three host plugin manifests are versioned together. The optional
`oberth statusline --limit 3` command uses the bridge's row, duration, ID and
evidence-reason functions for hosts with command status lines. Hosts without
Tasks or channels background one `oberth run wait` for the next hold or run end;
completion wakes the host to claim, fix and resume inside the hold window.
