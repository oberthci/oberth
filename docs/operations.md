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
`git-ssh` waits ≤75s on initial refusal only. Ctrl-C stops. DNS/key/pin and native SSH/HTTPS skip.
Retry fetch/connect when ready. Lost push? Check `git ls-remote oberth` and runs even if parked.
Refs and "Everything up-to-date" cannot prove CI. Operators trace `receive-<id>` in Git logs.
On 35→36 holds keep deadlines and workflow. Older branch runs lack `oberth-schedule`. Held commits
and terminal resume refuse reuse. Push resume runs full CI. In-place retry uses the stored spec.
## Read a failure
Use `oberth run list`, `oberth run get <run>` and `oberth log <run> <step>`. Use unique push/list
hex prefixes (8+) or full scheduled IDs. See trigger, schedule, rerun source, actor and assist.
Check Pod, exit code, step headers and wrench. Running and Fix-resume exclude recovered steps.
Probe races log at DEBUG. Page partial logs. Keep reasons (40 chars), refusals (80), remedies (120)
whole. [Pending steps](pipelines.md#plans-and-budgets) follow dependency levels. The web rails and
CLI/agent `┌│└` show parallel groups with visible ends. `secret` marks credential intent.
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
Reruns count by default. Non-pushers may use `oberth run rerun <run> --review-only` on clean passed
branch heads. `run_get` shows `review_only`. Promotion and release skip these runs even on failure.
[Advice](dev/LANES.md#failed-run-advice). Use `next:` (≤24h). `--timeout-s` 600s+30s. MCP repeats.
Timeout keeps work (exit 0), failure/refusal exits 1. Interrupt wins. Repeat hold list. Save pages.
```sh
oberth run wait <run>
oberth log <run> '<step>'
oberth run hold exec <run> --step '<step>' --argv '["pwd"]'
oberth run patch <run>
oberth run hold list <run>
oberth run resume <run> --step '<step>' --pod-uid <pod-uid> --hold-generation <generation>
oberth run wait <run>
```
Keep `--step` on the failure. For bad inputs add `--from-step gen` for the first bad `from_steps`
producer. Argo retries it and dependants in fresh Pods. If unavailable, seek a fresh build.
Commit in your checkout, then push without a run using a park-on-push key on the original branch
(`git push oberth HEAD:refs/heads/<run-branch>`). Resume with the full descendant SHA.
`oberth run resume <run> <commit> --step <step> --pod-uid <pod> --hold-generation <generation>`.
The held step sees the fix at HEAD. Omit patch and from_step. Deadlines and cancellation win.
`Next hold:` skips seen generations. Use `--follow`. Notice: 300s (assist.notice_ttl_seconds);
claim/exec/patch/resume opens for 1800s; a claim estimate ends it sooner. Holds print resume.
Use the claim answer's end. Hold lists can lag until the next successful probe, with no lag bound.
Exec skips sibling waits; stdin: 65536 bytes/60s. Old helpers refuse before recording inspection.
For read-only source, mv a sibling temporary file. Operators fix `pods/exec` refusals.
`oberth run hold release <run> --step <step> --category outside-container`. Uses Pod/run slots.
Fixable hold + listener pauses starts. Active steps finish. Pass/`go-on` continues; other ends stop.
Pod/init N+min(notice+assist, 4h). Command N. Timeout holds are patch-only. Resume resets N.
Capture/resume stop held processes including exec, restore the delivered Git index and clear stale
.git/index.lock. Other .git edits refuse resume. Fix live in the held step for workspace repairs,
resume to verify, then commit the fix and push unassisted. At the last hold before final resume,
use run_patch for the complete combined patch. Check sha256 against the final run_get patch_digest.
Show the complete patch to the person for review before committing. Verify at base_commit.
Make ONE fix commit. Use -o oberth.run=1 -o oberth.assist=0 for fresh CI.
An assisted run is never promotion evidence.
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
Bearer files refuse overwrite. Transfer privately, keeping bearer/key out of Git, reports and
chat. Paste only in this Sign in form, never a URL or argument. Storage/auth stay on this origin.
Use trusted profiles and sign out. The public shell has no runs. Read scope and action checks apply.
TTL 1h. `oberth uplink revoke browser-reader --reason 'End browser access'`. Copied data stays.
Plain text issues. `oberth issue update <id> --owner <name>` sets uplink/agent. `--owner=` clears.
`oberth issue list --owner <name> --json` gives `counts.owners`. `oberth issue lock <id> --release`
ends claims. Dated milestones show UTC owner lanes in Timeline or GET `/api/issues/{id}/timeline`.
## Issue work leases
Manual `verify_live` defaults off. Creator/admin enables it permanently. No deletion while open.
Git and the received head must agree on link. First release must follow opening or reopening.
On `issue.updated` check `issue_list` with `awaiting_verification=true`. Even if you linked it,
verify the fix live. Send `issue_append` with `text` and `verification` (`confirm` or `reject`).
Branch pushers or unknown pusher? Reject only. A tag alone permits confirmation. Unscoped admins
waive via `oberth issue close <id> --reason '<why>'`. Audit records `verification` as `waived`.
`OBERTH_AGENT` defaults to owner. Metadata then `agent` labels [bridges](agents.md#run-many-agents)
with one row per claim label or one idle row. Push `fix/<n>[-<n>...]-slug` (`-o oberth.agent=lane`).
Upstream access fills empty repos. Merged/deleted refs relink unless `verify_live` pins the branch.
Holder writes/fix pushes renew 1h. Active runs keep claims. 8 scoped `--repos`/`--branches` mappings
(`repo:branch` elsewhere). Close/release/delete or proven `fix/` merge by leading ID ends a claim.
Reads never renew. Sessions survive restart, expire at 60–61m idle, request close on EOF/signals.
Holders close/delete claimed issues. [Notes](dev/LANES.md#notes) label authors. Admins can use
`oberth issue lock <id> --takeover --release --reason '<why>'`. Omit `--release` to claim.
Claims/refusals get receipts. Warnings at ≤15m or ended. See `issue.leased` and `issue.released`.
Ended claims are Idle. Untouched issues show Not started. Backlog is explicit. Issue views/filters
read `host-agy`, `host-claude` and `host-codex` as `agent@host` unless labels and hosts are set.
## Grants and secrets
An administrator installs each `WorkflowTemplate` in the pipeline namespace. Oberth only reads it.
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
Each entry in the `schedules` list of the default branch's `.oberth/schedule.yaml` needs a unique
`name` and numeric five-field `cron`. Options include `branch`, `file`, `timezone` (UTC) and Argo
`concurrencyPolicy`. Set `file: .oberth/demo.yaml` to replace `.oberth/build.yaml` on that branch.
Release files refuse. Push grants apply. Argo uses the last admitted source. A manual trigger uses
that file at branch head. Push branches absent from the forge with `git push oberth <branch>`.
Use `{{...}}` only in `spec.templates`. Keep other fields and `templateDefaults` literal. A branch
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
### Schedule notifications
A schedule selecting a non-build file can opt into either or both options. For example,
```yaml
schedules:
- name: demo-nightly
  file: .oberth/demo-nightly.yaml
  cron: "0 2 * * *"
  notify:
    issueOnFailure: true
    outcome: {step: drive, parameter: night}
```
`issueOnFailure` opens or updates one issue per repository, entry, branch and file on final
failure. Watch `issue.updated`. A later automatic unassisted success closes it. A skip, cancellation,
manual trigger, rerun or main build leaves it alone. Argo can suppress a night without creating a run.
For `outcome`, declare the named output on one static step without a default, for example
`outputs: {parameters: [{name: night, valueFrom: {path: /tmp/night}}]}`.
Write exactly `ran` on completion or `skipped` for an intentional skip and exit zero. The final
successful attempt supplies the value. Failure wins. Missing or invalid output fails reporting.
A skip keeps native status `passed` with “Skipped by workflow” and `schedule_skipped: true` in
run results and `run.finished` data. It is excluded from Passed today. The marker works with
secrets, carries no free text and grants no report access. Keep durable reports outside logs.
## Events and cursors
Other uplinks use `oberth review record --repo R --sha SHA --run-id ID --verdict ok --text NOTE`.
Full IDs, `ok` or `changes`, 1–240 chars, optional same-repo `--issue-id N`. Links in `issue_get`.
`run_get`/`commit_status` show latest 20 and `more_reviews`. `review.recorded` alerts pushers.
Even parked pushes bar [review](releasing.md#agent-promotion). `oberth audit` shows admin receipts.
`oberth events wait --after-id 0 --repos '["<repo>"]' --kinds '["run.updated"]'
--refs-glob '["refs/heads/*"]' --json`. Array filters include `--run-ids`. `--own` is boolean.
Stars stop at `/`. Save `next_after_id` for `--after-id` on timeout/empty. Drain and skip seen IDs.
On gaps reread state and use its cursor. `run.updated` prompts a read. Events grant no authority.
## Retention and publication
`oberth run get <run> --view full --json` shows retained reports. Log purge leaves them intact.
Use only public data. Reports have no scrub option. Backups with `--with-history` include them.
[Branch rehearsals](releasing.md#rehearse-without-a-tag) use CI grants and give no release evidence.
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
