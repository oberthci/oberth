# Operate Oberth
Readiness: `oberth system status`; CI: `oberth commit status <ref>`. After replacing the signing
key, run upgrades with the new release's client; an older client pins the earlier key and refuses
the new release. [Install](install.md): upgrade, backup, unseal. Rollback below v0.30.28: revoke
release delegations; a dead server needs `--force-downgrade-without-grant-check`. Repeated not ready
results never authorize an upgrade, rollback or restart. Inspect the reported component and remedy;
keep observing runs in flight. Maintenance needs explicit authorization for its target and changes
after reviewing active runs. k3s >=1.32: [recipe](../hack/capacity/README.md#s1a-host-profile).
Schema 17 → 16: restore the pre-upgrade backup before starting the older server. Shared payloads
remain for the database lifetime, including after schedule pruning; runs, receipts and immutable
audit details share digests; unreferenced blobs keep consuming disk without reference accounting.
## Git during upgrades
`git-ssh` waits ≤75 s only on initial connection refusal; Ctrl-C stops. DNS/key/pin errors do not.
"Not ready": wait, retry. Lost push reply (parked too): `git ls-remote oberth`; compare refs before
repeating. Use that remote; refs do not prove CI. Native SSH/HTTPS use Git's errors, with no wait.
After loss, "Everything up-to-date" proves nothing. Retry refused connections/fetch when ready.
## Read a failure
Read `oberth run list`, `oberth run get <run>` and `oberth log <run> <step>`. Use push/list IDs:
unique hex prefixes (8+ characters), or full scheduled IDs. Runs list trigger, schedule, rerun
source, actor and assist use. Run messages, the wrench and step headers explain the assist outcome.
Running and Fix-resume counts exclude recovered steps. Detail shows Pod, message and exit code.
Reasons fit 40 characters, refusals 80 and remedies 120. Page incomplete logs. [Pending
steps](pipelines.md#plans-and-budgets) follow dependency levels. The web rails and CLI/agent `┌│└`
show parallel groups with visible ends. No duration means unknown. `secret` marks credential intent.
`Earlier failure lines:` are ordered and deduped within 40 lines/4 KiB, counting omissions.
Runs may be Argo-queued, waiting, running, passed, failed or cancelled. Holds show live containers.
Backfill keeps history. Failed archives log and back off to an hour. Finish removes owned Pods after
log handoff. Unfinished Pods are stopped first; unscheduled, unstarted Pods get never-ran receipts.
Archive guards give up after 24 hours of failed collection. Workflow TTL: 300 seconds after success,
24 hours after failure. Archived cancelled runs use TTL zero. Eligible finished log bodies are
evicted above the 2 GiB budget; indexes and trim receipts remain. See [retention
settings](install.md#review-and-install) and [Workflow TTL settings](../charts/oberth/values.yaml).
All bodies count; protected ones stay. Timing expires 30 days after finish during daily maintenance.
Passing and publication are separate; check publication if a tag has not reached the forge.
## Wait, retry and assist
Failed runs: follow the [run advice](dev/LANES.md#failed-run-advice). Receipts explain fallback.
Rerun: `oberth run rerun <run>`. `--timeout-s` spans 600s waits plus 30s for summary; MCP calls
again. Timeout leaves work running (exit 0); failure/refusal/unavailability: 1. Caller interruption
wins. Follow `next:` from push. Wait up to 24h or until held. Repeat using the hold list.
Save and review each patch page before resuming. Held exec refuses or undoes Git metadata writes.
For a committed repair, use the same branch and a descendant of the run commit.
Commit in your checkout, push without a run using a park-on-push key, then resume with the full commit.
The held step sees the fix at HEAD. The server records the commit diff. Omit patch and from_step.
Use a current hold with delivered source and keep the admitted execution unchanged.
Push with `git push oberth HEAD:refs/heads/<run-branch>`, then run
`oberth run resume <run> <commit> --step '<step>' --pod-uid <pod-uid> --hold-generation <generation>`.
```sh
oberth run wait <run>
oberth log <run> '<step>'
oberth run hold exec <run> --step '<step>' --argv '["pwd"]'
oberth run patch <run>
oberth run hold list <run>
oberth run resume <run> --step '<step>' --pod-uid <pod-uid> --hold-generation <generation>
oberth run wait <run>
```
Usable holds print resume. `Next hold:` skips known generations with notices in text mode.
Held logs end without `--follow`. Notice: 300s (assist.notice_ttl_seconds). Claim, exec, patch,
resume or pusher log grants 1800s TTL. Exec stdin: 65536 bytes/60s max. Older helpers refuse before
recording inspection. Exec needn't wait for siblings. Read-only source: write a sibling file and mv.
`oberth run hold release <run> --step <step> --category outside-container`. Holds use Pod/run
capacity for TTL. With a listener, a fixable hold pauses new steps. Running steps finish. A pass or
`go-on` release continues. Other releases, expiry or final failure end the paused run.
H=min(notice+assist, 4h). Pod budget N+H, command N. Init/source delivery may last
N+H but cannot start the user command late. Timeout holds: patch-only (no exec); explicit resume
resets N. Workflow deadlines and cancellation win.
Fix live in the held step for workspace repairs, resume to verify, then
commit the fix and push unassisted. At the last hold before final resume, save
the complete combined patch with run_patch. Check sha256 against the final run_get patch_digest;
apply and verify at base_commit C. Show the complete patch to the person for review before
committing. Make ONE fix commit. Push unassisted for a fresh run with -o oberth.run=1. Assist opt-in with all steps passing and no
interventions stays ordinary evidence. An assisted run is never promotion evidence. assist_count
counts attempted interventions, including no-exec resume and unknown dispatch; refusals without
rerun dispatch count zero. Binary files use the same path and size checks. Never print secrets,
credential files or the environment during assistance. Passed before patch is stale. Changed
artifact inputs refuse resume.
[Fix/resume](../internal/api/skills/oberth-ci/references/fix-resume.md). Cancel:
`oberth run cancel <run>`; purge: `oberth run purge --id <run> --what logs --reason <reason>`. Saved
patches use at most 2,200 MiB, with the old file during atomic replacement; saves keep 8 MiB and an
inode free for state writes. Pressure removes only oldest ended patches with no unfinished
operation. Before rollback to v0.30.51, export needed patches and copy the state volume: its startup
drops patch files above 16 MiB and it refuses new repairs above 64 MiB stored.
## Browser access
Light Dracula by day is the default. The Theme button saves a light or dark choice.
Keep `public.url` directly reachable with end-to-end mTLS for CLI, MCP and uplinks. Browser proxies:
set `public.web_urls` via `--web-url` at [install/upgrade](install.md#review-and-install).
Extra origins allow bearer sessions, never certificates or enrollment. Match scheme, host and port;
suffixes, other ports and HTTP refuse. Requests without Origin keep existing rules. Open the browser
URL/watch link; direct URLs allow bearer or browser certificate. On the admin profile, create a
short-lived credential outside Git with an unused identity name; `--ssh-public-key` is only for Git.
Scope: upstream (all repos) or exact `upstream/organization/name`; `["*"]` lifts it, `[]` refuses.
One public PEM CSR: `--csr-file x.csr`/`--csr "$(cat x.csr)"`/`--csr="$(cat x.csr)"`; keep key local
```sh
mkdir -m 700 <private-directory>
oberth uplink add --identity browser-reader --scope '["<upstream>"]' \
  --bearer-file <private-directory>/browser.token --ttl 1h --reason 'Browser access'
```
The private bearer file refuses overwrites. Keep bearer/key out of Git, reports and chat; transfer
privately. Paste only into this installation's Sign in form, never a URL or argument. Storage and
authorization headers use only this origin. Sign out; use trusted profiles on shared machines. The
public shell has no run data. Reads obey scope; actions need state/authority. TTL: 1h; revoke:
`oberth uplink revoke browser-reader --reason 'End browser access'`
Revocation cannot retract copied data. Issue bodies are plain text. An administrator closes a CI
issue with `oberth issue close <id> --reason '<why>'`. Views use claims, live runs and delivery.
Only review and waiting are authored; waiting requires a reason. Clear work_status to end a handoff.
## Issue work leases
`OBERTH_AGENT` sets the CLI/bridge label ([lanes](dev/LANES.md)). A call's `agent` wins.
Push uses `-o oberth.agent=lane`. Labels default to the owner and grant no access.
Agents online counts [live stdio bookings](agents.md#run-many-agents), even without claims.
Push `fix/<n>[-<n>...]-slug` claims open issues you may edit. Merged or deleted branches can relink
without takeover. With upstream access, a manual issue there gets the pushed repo if none was set.
Holder writes/fix pushes renew 1h; queued/running/held/lock-waiting runs keep claims live.
8 scoped `--repos`/`--branches` mappings (`repo:branch` elsewhere). Reads never renew; no heartbeat.
Review/waiting/close, release, deletion or a proven `fix/` merge by leading ID ends the claim (slug optional).
New work after an end gets a new claim.
Issue bridge generations survive restart and idle out in 1h. EOF/INT/TERM/HUP asks to close.
Leases limit status/close/delete to holders. Admins need reasons. Appends label authors.
See [issue notes](dev/LANES.md#notes).
Admin: `oberth issue lock <id> --takeover --release --reason '<why>'`; omit `--release` to claim.
Receipts name claim/refusal; issue answers warn at ≤15m or ended. `issue.leased`/`issue.released`:
leases; `issue.updated`: edits. Ended claims are Idle; untouched work stays Backlog.
`oberth issue list --working` / `issue_list {"working":true}`: agent/host, run/state/time left.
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
Sealed patches last 24h after finish, even without resume dispatch, across collection/loss/restart.
Until wall-clock expiry, local Git retains full source history, including deleted files/secrets.
No Git byte cap. Reads enforce current authority/secrets and stop at expiry. Cleanup: hourly Git GC,
10-min patch sweep; failures/clock reversal/other refs delay deletion. Backups omit patches/cache.
Events: 30 days; progress: 24h or newest 10,000, whichever removes first. Terminal/hold/publication
retention stays; timeouts/retention cancel no work. Logs: 64 MiB/run. Purged/cut/running/empty
output differ: read reason/detail. Stream end does not prove completion. `oberth log <run>` follows
output/reports observed result; refusals keep remedies. Recheck after reconnects/removal.
`oberth publication list --repo <repo>` shows deliveries. Pending/failed rows form the outbox apart
from push recovery. `oberth publication retry` retries; `oberth publication abandon` abandons;
help names ID/reason. Publication follows delivery of the admitted tag, tested commit and receipt.
