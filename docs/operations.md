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
## Read a failure
Read `oberth run list`, `oberth run get <run>` and `oberth log <run> <step>`. Use push/list IDs:
unique hex prefixes (8+ characters), or full scheduled IDs. Runs list trigger, schedule, rerun
source, actor and assist use. Detail: Pod, message, exit code. Show full text: status reasons fit 40
characters; refusals 80, remedies 120. Page incomplete logs. [Pending
steps](pipelines.md#plans-and-budgets) follow dependency levels; web rails and CLI/agent `┌│└` marks
enclose parallel groups with visible ends. Missing duration is unknown. `secret` means credential
intent. Failed/held tails add `Earlier failure lines:` to log detail; whole markers stay ordered
within 40 lines/4 KiB, counting omissions and excluding duplicates. Runs may be Argo-queued, waiting
for a node, running, passed, failed or cancelled. Holds show live eligible containers. Backfill
keeps history; failed archives log a reason and back off to an hour. Finish removes owned Pods after
log handoff. Unfinished Pods are stopped first; unscheduled, unstarted Pods get never-ran receipts.
Archive guards give up after 24 hours of failed collection. Workflow TTL: 300 seconds after success,
24 hours after failure. Eligible finished log bodies are evicted above the 2 GiB budget; indexes and
trim receipts remain. See [retention settings]( install.md#review-and-install) and [Workflow TTL
settings](../charts/oberth/values.yaml). All bodies count; protected ones stay. Timing expires 30
days after finish during daily maintenance. Passing and publication are separate; check publication
if a tag has not reached the forge.
## Wait, retry and assist
Wait: `oberth run wait <run>`; rerun: `oberth run rerun <run>`. `--timeout-s` spans 600s waits; CLI
adds 30s for summary. MCP callers call again. Timeout leaves work running: exit 0;
failed/cancelled/refused: 1. Caller interruption wins. Reruns create runs; moved refs may need push.
Admins rerun releases. [Retry](agents.md). Exec/patch failure, refusal or unavailability: exit 1.
Hold notice: 300s (assist.notice_ttl_seconds); first exec/logs/patch/resume grants TTL (1800s).
Hold logs: `oberth-hold: command exited N`, idle UTC deadline and release guidance; pusher/admin.
`- failed: exit N`: recorded failed-command code; `unknown (exit code not recorded)`: no resume
audit record. Opt out: -o oberth.assist=0. `oberth run hold list <run>`: exact steps/eligibility.
`run wait --until held`: actionable. Sources read-only: write a sibling temporary file; mv. Release:
`oberth run hold release <run> --step <step> --category outside-container`. Idle holds use Pod/run
capacity until TTL. Pauses cap at 4h from first failure. Reruns obey native deadlines; failures
after TTL end assistance. Native time caps TTL. Deadlines allow arming; refusal: `native deadline
too soon`. Outside templates, use sealed `{{workflow.parameters.x}}`. With consent, use `run hold
exec`; run_resume reruns current hold_generation; repeat in the same run and Pod while siblings run.
Never commit or push between live fixes. Fix live in the held step; resume to learn whether the fix
works; then commit the fix and push unassisted. At the last hold before final resume, save the
complete combined patch with run_patch. Check sha256 against the final run_get patch_digest; apply
and verify at base_commit C. Show the complete patch to the person for review before committing.
Make ONE fix commit; RF: -o oberth.run=1. Assist opt-in with all steps passing and no interventions
stays ordinary evidence. Sealed patches last until collection/native loss. run_get freezes
assistance_exclusion cause and step. An assisted run is never promotion evidence. assist_count
counts attempted interventions, including no-exec resume and unknown dispatch; refusals without
rerun dispatch count zero. Revert the binary change before release. Never print secrets, credential
files or the environment during assistance. Passed before patch is stale.
[Fix/resume](../internal/api/skills/oberth-ci/references/fix-resume.md). `oberth run cancel <run>`
stops work. Purge: `oberth run purge --id <run> --what logs --reason <reason>`; reread after lost
replies. Changed artifact inputs refuse resume.
## Browser access
Keep `public.url` reachable directly with end-to-end mTLS for CLI, MCP and uplinks. For a browser
proxy, set additional `public.web_urls` through [install or upgrade](install.md#review-and-install)
using `--web-url` for bearer sessions only. Extra origins cannot authorize certificate sessions or
enrollment. Match scheme, host and port exactly; suffixes, other ports and HTTP refuse. Requests
without Origin keep existing rules. Open the browser URL or watch link for Runs, Repositories,
Issues and Status. On the direct URL, use a bearer or browser certificate. Create a short-lived
credential outside Git on the admin profile; add `--ssh-public-key` only for Git access.
Choose an unused identity name. Scope accepts upstream names (every repository there) or exact
`upstream/organization/name` repositories. Only `["*"]` lifts the limit; `[]` refuses.
One public PEM CSR: `--csr-file x.csr`/`--csr "$(cat x.csr)"`/`--csr="$(cat x.csr)"`; keep key local
```sh
mkdir -m 700 <private-directory>
oberth uplink add --identity browser-reader --scope '["<upstream>"]' \
  --bearer-file <private-directory>/browser.token --ttl 1h --reason 'Browser access'
```
The new private bearer file refuses overwrites. Keep bearer/key out of Git, reports and chat.
Transfer privately; paste only into this installation's Sign in form, never a URL or argument. The
browser stores and sends it only for this origin, using the authorization header. Sign out; use
trusted profiles on shared machines. The public shell has no run data. Reads obey scope; actions
need suitable state and authority. Bearer TTL: 1h; revoke to end access:
```sh
oberth uplink revoke browser-reader --reason 'End browser access'
```
Revocation cannot retract copied data. Issue bodies are plain text. An administrator closes a CI
issue with `oberth issue close <id> --reason '<why>'`. Open issues go stale after 24 hours unchanged
(1 if `active`): `server.runtime.issue_stale_after_seconds`,
`server.runtime.issue_active_stale_after_seconds`.
## Issue work leases
`OBERTH_AGENT` sets CLI/bridge label and short host; MCP uses `agent`/`host` (default: caller).
Leases fence work by authenticated owner plus agent/host; labels alone cannot claim another
owner’s live lease. Same-owner callers can reuse labels; leases coordinate work, not access.
A 1h issue-set lease renews on holder writes/claims. Only holders set live `work_status`, except
admins with audited reasons. Appends show author labels.
Review/waiting/close ends membership; admins break via `oberth issue lock <id> --takeover --release
--reason '<why>'` (omit `--release` to claim). Holder pushes after acquisition on
`fix/<n>[-<n>...]-slug` link leading IDs. `--repos`/`--branches`: up to eight scoped mappings;
branches elsewhere use `repo:branch`. Queued/running/held/lock-waiting runs keep unended leases live.
Read-time expiry/session end: no durable writes, timer or heartbeat. Bridges end after 1h without
calls; EOF/interrupt/TERM/HUP sends one best-effort close notice. Reconnect restores the same session
after a server restart; until reconnect it is ended. `issue.leased`/`issue.released` mean lease
changes; `issue.updated` means revised content.
Active expired work is stale after >2h: `was <agent>, <age>` since lease end. `oberth issue list
--working` / MCP `issue_list {"working":true}` show agent/host, run ID/state, time left. Header
agents count live leases/sessions; milestones show `N moving · M agents` with Hide idle.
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
Ordinary events remain 30 days; progress remains 24 hours or the newest 10,000, whichever removes
first. This changes no terminal, hold or publication retention. Retention and timeouts cancel no
work. Logs default to 64 MiB per run. Purged, cut, running and empty output differ: read reason and
detail. A stream ending does not prove completion. `oberth log <run>` follows output and reports the
observed result; permission refusals keep their remedy. Recheck state after reconnects or removal.
`oberth publication list --repo <repo>` shows deliveries. Pending/failed rows form the outbox apart
from push recovery. `oberth publication retry` retries; `oberth publication abandon` abandons;
help names ID/reason. Publication follows delivery of the admitted tag, tested commit and receipt.
