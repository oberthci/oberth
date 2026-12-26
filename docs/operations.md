# Operate Oberth
Readiness: `oberth system status`; CI: `oberth commit status <ref>`. After replacing the signing
key, run upgrades with the new release's client; an older client pins the earlier key and refuses
the new release. [Install](install.md): upgrade, backup, unseal. For rollback below v0.30.28, revoke
release delegations. Dead server: `--force-downgrade-without-grant-check`. Repeated not ready
results never authorize an upgrade, rollback or restart. Inspect the reported component and remedy;
keep observing runs in flight. Maintenance needs explicit authorization for its target and changes
after reviewing active runs. k3s >=1.32: [recipe](../hack/capacity/README.md#s1a-host-profile).
Schema 17 → 16: restore pre-upgrade backup before starting the older server. Shared payloads remain
for the database lifetime, including after schedule pruning; runs, receipts and immutable audit
details share digests; unreferenced blobs keep consuming disk without reference accounting.
## Git during upgrades
`git-ssh` waits ≤75s only on initial connection refusal. Ctrl-C stops; DNS/key/pin errors skip wait.
"Not ready": wait/retry. Lost push reply, parked too: compare refs via `git ls-remote oberth` before
retry. Refs prove no CI. Native SSH/HTTPS use Git errors without wait. After loss,
"Everything up-to-date" proves nothing. Retry refused connections/fetch when ready.
## Read a failure
Read `oberth run list`, `oberth run get <run>` and `oberth log <run> <step>`. Use unique push/list
hex prefixes (8+ chars) or full scheduled IDs. See trigger, schedule, rerun source, actor and assist
use. Run messages, the wrench and step headers show assist outcomes. Running and Fix-resume counts
exclude recovered steps. Check Pod, message, exit code. Probe races at resume, release or expiry log
at DEBUG. Show full reasons (40 chars), refusals (80), remedies (120). Page partial logs. [Pending
steps](pipelines.md#plans-and-budgets) follow dependency levels. The web rails and CLI/agent `┌│└`
show parallel groups with visible ends. No duration means unknown. `secret` marks credential intent.
`Earlier failure lines:` keep whole, ordered/deduped markers within 40 lines/4 KiB; count omissions.
Argo: queued/waiting for node/running/passed/failed/cancelled. Holds show live eligible containers.
Backfill keeps history. Failed archives log and back off to 1h. Finish removes owned Pods after log
handoff. Unfinished Pods are stopped first, and unscheduled, unstarted Pods get never-ran receipts.
Archive guards give up after 24 hours of failed collection. [TTL](../charts/oberth/values.yaml) is
300 seconds after success, 24 hours after failure or 0 if cancelled and archived. Eligible finished
log bodies are evicted above the 2 GiB budget; indexes and trim receipts remain. All bodies count;
durable fences stay. Timing expires 30 days after finish during daily maintenance. Even on success,
check publication if a tag has not reached the forge. [Retention](install.md#review-and-install).
## Wait, retry and assist
[Run advice](dev/LANES.md#failed-run-advice). `oberth run rerun <run>`. Follow push `next:` (≤24h).
`--timeout-s`: 600s + 30s. MCP repeats. Work stays on timeout (exit 0); failure/refusal exit 1.
Interrupt wins. Repeat from hold list; save/review each patch page.
```sh
oberth run wait <run>
oberth log <run> '<step>'
oberth run hold exec <run> --step '<step>' --argv '["pwd"]'
oberth run patch <run>
oberth run hold list <run>
oberth run resume <run> --step '<step>' --pod-uid <pod-uid> --hold-generation <generation>
oberth run wait <run>
```
If a passing step may have produced bad input, inspect its logs before retrying.
Keep `--step` on the held failure. Add `--from-step gen` only if the matching live hold lists
`gen` in `from_steps`. Choose the earliest affected producer. Argo retries it and its dependants
in fresh Pods with the combined patch. Unrelated passes stay. Check again after siblings finish.
If the needed step remains unavailable, admission changed or the deadline is too close, preserve
the reviewed changes locally and release the superseded hold. With push consent, commit and
request a fresh build with `-o oberth.run=1 -o oberth.assist=0`. Never rerun only the consumer
against known bad inputs.

Commit in your checkout on the original branch, then push without a run using a park-on-push key
(`git push oberth HEAD:refs/heads/<run-branch>`). Resume with the full descendant SHA.
`oberth run resume <run> <commit> --step <step> --pod-uid <pod> --hold-generation <generation>`.
The held step sees the fix at HEAD. Omit patch and from_step.
`Next hold:` skips seen generations. Use `--follow`. Notice: 300s (assist.notice_ttl_seconds);
claim/exec/patch/resume opens for 1800s; a claim estimate ends it sooner. Holds print resume.
Use the claim answer's end. Hold lists are observer snapshots; a pre-claim probe can publish the
old window after the answer. A fresh successful observation refreshes it; there is no lag bound.
Exec skips sibling waits; stdin: 65536 bytes/60s. Old helpers refuse before recording inspection.
For read-only source, mv a sibling temporary file. Operators fix `pods/exec` refusals.
`oberth run hold release <run> --step <step> --category outside-container`. Uses Pod/run slots.
Fixable hold + listener pauses starts. Active steps finish. Pass/`go-on` continues; other ends stop.
H=min(notice+assist, 4h). Pod/init: N+H; command N, no late start. Deadlines/cancellation win.
Timeout holds: patch-only (no exec); explicit resume resets N.
Capture/resume stop held processes including exec, restore the delivered Git index and clear stale
.git/index.lock. Other .git edits refuse resume. Fix live in the held step for workspace repairs,
resume to verify, then commit the fix and push unassisted. At the last hold before final resume,
use run_patch for the complete combined patch. Check sha256 against the final run_get patch_digest.
Show the complete patch to the person for review before committing. Verify at base_commit.
Make ONE fix commit; fresh CI: -o oberth.run=1. An assisted run is never promotion evidence.
Assist opt-in with all steps passing and no interventions stays ordinary evidence. assist_count
counts attempted interventions, including no-exec resume and unknown dispatch. Refusals without
rerun dispatch count zero. Binary files use the same path and size checks. Never print secrets,
credential files or the environment during assistance. Passed before patch is stale; changed
artifact inputs refuse resume. [Stats](dev/fix-resume-stats.md).
`oberth run cancel <run>`; `oberth run purge --id <run> --what logs --reason <reason>`.
Patches: 2,200 MiB incl. prior file; reserve 8 MiB + one inode. Evict oldest ended patches with no
pending work. For v0.30.51 rollback, export patches and copy state. Drops >16 MiB; blocks >64 MiB.
## Browser access
Light Dracula by day is default. Theme saves light/dark. Keep `public.url` directly reachable with
end-to-end mTLS for CLI, MCP, uplinks. Browser proxies: set `public.web_urls` via `--web-url` at
[install/upgrade](install.md#review-and-install). Extra origins allow bearer sessions only; no
certificates/enrollment. Exact scheme/host/port; suffixes, other ports and HTTP refuse. No Origin:
existing rules. Open URL/watch link. Direct URLs allow bearer or browser certificate. Admin profile:
short-lived credential outside Git, unused identity. `--ssh-public-key` is only for Git. Scope:
upstream (all repos) or exact `upstream/organization/name`; `["*"]` lifts it, `[]` refuses. One
public PEM CSR: `--csr-file x.csr`/`--csr "$(cat x.csr)"`/`--csr="$(cat x.csr)"`; keep key local
```sh
mkdir -m 700 <private-directory>
oberth uplink add --identity browser-reader --scope '["<upstream>"]' \
  --bearer-file <private-directory>/browser.token --ttl 1h --reason 'Browser access'
```
Private bearer files refuse overwrite. Keep bearer/key out of Git, reports and chat. Transfer
privately. Paste only in this installation's Sign in form, never a URL or argument. Storage and
auth headers stay on this origin. Sign out; use trusted shared-machine profiles. Public shell has
no run data. Reads obey scope. Actions need state/authority. TTL: 1h. Revoke:
`oberth uplink revoke browser-reader --reason 'End browser access'`. Copied data stays. Issue bodies
are plain text. Admins close with `oberth issue close <id> --reason '<why>'`. Views use claims, live
runs and priority. End a claim with `oberth issue lock <id> --release`.
## Issue work leases
`OBERTH_AGENT` defaults to the owner. Push: `-o oberth.agent=lane`. Call metadata, then `agent`,
selects the label and child lease, including on issue tools. Labels grant no access. Each [booked
bridge](agents.md#run-many-agents) shows one row per live claim label or one if idle. A push of
`fix/<n>[-<n>...]-slug` claims open editable issues. Merged/deleted refs relink without takeover.
With upstream access, manual issues there get pushed repo if unset. Holder writes/fix pushes renew
1h; queued/running/held/lock-waiting runs keep claims live. 8 scoped `--repos`/`--branches`
mappings (`repo:branch` elsewhere). Reads never renew; no heartbeat. Close, release,
deletion or proven `fix/` merge by leading ID (slug optional) ends the claim. New work gets a new
claim. Issue sessions survive restarts and expire after 60–61m idle. EOF/INT/TERM/HUP asks to close.
Only holders close or delete claimed issues. Admins need reasons. [Appends label
authors](dev/LANES.md#notes). Admin: `oberth issue lock <id> --takeover --release --reason '<why>'`.
Omit `--release` to claim. Receipts name claim/refusal. Issue answers warn at ≤15m or ended.
`issue.leased`/`issue.released` record leases. `issue.updated` records edits. Ended claims are Idle.
Untouched work shows as Not started. Backlog priority is reserved for explicitly requested work.
`oberth issue list --view in-progress` shows `agent@host` when known. Issue views and filters
also read `host-agy`, `host-claude` and `host-codex` this way. Explicit labels and hosts win.
## Grants and secrets
When the store refuses TCP connections, `system status` can wait 5 s; `access list`, `access allow`
and `access revoke` can wait 10 s for store checks. Failed presence checks leave `unknown`.
DNS uses the caller's deadline; each TCP connect has a 1 s timeout within a 10 s retry window.
`oberth access list --repo <repo> --kind store_path --json` lists grants and `default_branch_only`;
admins see `present`, `missing` or `unknown`. `--default-branch-only` on `access allow` or
`secret put` needs fresh default-ref proof; other runs withhold credentials and say why. Store and
projected identities use separate default-only principals. Operator pushes must extend the fresh
forge head; schedule children get fresh proof; release workflows refuse the flag. Plain `secret put`
refuses a condition change. Repeat the flag to rotate; change it by revoke, `access allow`, then the
put that approval prints. Revoke invalid grants: `access revoke --repo <repo> --grant-id <id>`.
`Grant revoked; secret still stored.` means repair and repeat; copied data cannot be retracted.
`access dismiss` handles pending requests. Declarations grant nothing; audit records requests.
A `device` grant hands out a device; see [secret writes](pipelines.md#secrets-and-identity).
Approve resource grants with the [recipe](pipelines.md#kubernetes-resources-and-virtual-machines).
Admins delegate `release-rerun`/`release-identity`: `oberth access allow --kind <kind> --repo <repo>
--identity <uplink>`; list/revoke same tuple (live scope). Only exact repositories are supported;
upstream-scoped delegations are unavailable. Latest failed release only; non-infra failures get one
delegated rerun per tag (admin ones don't count). Exact plans and complete receipts (all retries)
must prove no run of its ref reached publish/credentials. Unknown proof refuses.
Identity confirms a pending recipe's exact file/step/audience before any publish or identity grant.
Revoked grants block. `delegation.used` audits grant, target, outcome, failed steps; error refuses.
Live pins: `oberth access allow --kind source-pin <consumer> <producer>`; no drain or key rotation.
Revoke: `oberth access revoke <consumer> --kind source-pin --producer <producer>`; audited.
Decisions: `oberth access list --kind source-pin --revoked`. Revocations override installer pins.
Install/upgrade: `--source-pin C=P`, `--no-source-pins`; `--detail` counts effective pairs.
Full backups encrypt store data and installation Secrets; database-only excludes both. Keep
originals: `recovery` unseals, but cannot restore. See [backup and recovery](install.md#back-up).
Install configures the bundled store; external checks need an operator Pod on the store network:
```sh
oberth secretstore check --config <server-config> \
  --ca-file <store-ca-file> --token-file <operator-token-file>
oberth secretstore setup --config <server-config> \
  --ca-file <store-ca-file> --token-file <operator-token-file>
```
`--config`: store address/audience; `--ca-file`: CA; `--token-file`: private OpenBao operator token.
The administrator profile lacks them; a projected Kubernetes login token is not an operator token.
`check` reads rules; `setup` writes static roles/policies only for reviewed repair.
## Schedules and the one run cap
`.oberth/schedule.yaml` on the default branch contains a `schedules` list. Each entry has a unique
`name`, numeric five-field `cron`, optional `branch` and `timezone`, and Argo `concurrencyPolicy`.
UTC is default; named shortcuts and seconds refuse. Each entry selects its branch's build pipeline,
never a release, with a push's grants and its own source as last admitted. A branch on the forge is
found too; push others: `git push oberth <branch>`. Put `{{...}}` only in `spec.templates`; keep
other `spec` fields literal: Pod metadata, arguments, volumes and `templateDefaults`. A branch
cannot contain `{{`. Pushed runs have neither restriction. Preparation refuses before publishing and
names the field. Literal-field refusal: `"schedule field must be literal"`: "Move the expression
into a template; schedules need literal spec-level fields." Dynamic-branch refusal: `"schedule ref
contains template syntax"`: "Rename the branch without '{{'."
```sh
oberth schedule list --repo <repo>
oberth schedule pause --repo <repo> --entry <entry>
oberth schedule resume --repo <repo> --entry <entry>
oberth schedule trigger --repo <repo> --entry <entry>
```
`oberth schedule list`: repository, pause state and any refusal. Pause stops future admission;
accepted work stays. The list does not predict the next occurrence. Argo owns firing/overlap.
`oberth lock status`: holders. Set `activeDeadlineSeconds`: unrecorded runs wait until expiry.
## Events and cursors
`oberth events wait --after-id <cursor>` observes authorized durable events; `oberth audit` gives
administrator action receipts. Progress observations are not audit records. `--repos`, `--run-ids`,
`--refs-glob` and `--kinds` take JSON arrays, even for one item; `--own` is a boolean. Start at 0:
`oberth events wait --after-id 0 --repos '["<repo>"]' --kinds '["run.updated"]'
--refs-glob '["refs/heads/*"]' --json`
Scope applies before output; a glob's star never crosses a slash. Save the JSON `next_after_id` for
the next `--after-id`, even on an empty page or timeout. Do not derive it from visible events. Drain
more pages before waiting, skip handled IDs, and resume after the saved cursor on reconnect. After a
gap, reread current run/repository state and resume from the returned cursor. `run.updated` asks
observers to reread progress; it authorizes no action. Incomplete history is no permanent snapshot.
## Retention and publication
Sealed patches last 24h after finish across collection/loss/restart, even without resume dispatch.
Local Git: full source history incl. deleted files/secrets until wall-clock expiry, no byte cap.
Reads check current authority/secrets and stop at expiry. Hourly Git GC, 10-min patch sweep.
Failures/clock reversal/other refs delay deletion. Backups omit patches/cache. Events: 30d.
Progress: 24h or newest 10,000, whichever removes first. Terminal/hold/publication retention stays.
Timeouts/retention cancel no work. Logs: 64 MiB/run. Purged/cut/running/empty: read reason/detail.
Stream end proves no completion. `oberth log <run>` follows output/reports observed result; refusals
keep remedies. Recheck after reconnect/removal. Pending/failed outbox excludes push recovery.
`oberth publication list --repo <repo>`; `oberth publication retry` / `oberth publication abandon`
(help: ID/reason). Publication follows delivery of admitted tag, tested commit and receipt.
