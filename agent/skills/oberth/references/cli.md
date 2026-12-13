# CI without MCP Tasks

MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.

Use the verified absolute CLI/profile from setup.
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; reuse consent for the same concrete action.
Keep `oberth run wait <run>` active in a background shell; use `oberth log <run>` for live logs.
Avoid repeated snapshots. Reattach unfinished waits after timeout.
Exit 1 includes failed/cancelled runs.

For live repair:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 -o oberth.assist=1`.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep claims.
OBERTH_AGENT sets oberth.agent; review/waiting/close, release, deletion or merge ends claims.
Assistance is on for eligible branch runs by default; -o oberth.assist=0 opts out.
Without oberth.run or oberth.resume the push is parked. Use the receipt's exact run ID.
Keep finished observation; also use `oberth run wait <run> --until held` for holds.
For the next hold, copy its printed --after-holds command; it skips those generations.
Read `oberth run hold list <run>` for actionable, detail and remedy; blocked holds may stay visible.
Wait-until-held requires resume readiness; siblings may run. Follow refusals and remedies. Use step
names exactly as listed, never templates.
Read failure: `oberth log <run> <step> --tail --pattern <pattern>`.
Held logs finish now; --follow explicitly waits. Failure tails print a search command.
Default offers: pusher or administrator.
Exec may fix eligible held branch runs under current authority and secret-route guards.
Reuse assisted push consent; review the current step, argv and timeout:
`oberth run hold exec --id <run> --step <step> --argv '["pwd"]'`.
Pipe up to 65536 bytes with --stdin; MCP stdin is a string. Sources are read-only: write a sibling
temporary file and mv it over the source. Never change mounts or replay uncertain exec. Commands use
step identity and mounts; they can change outputs.
Never print secrets, credential files or the environment during assistance; accept all refusals.
Resume saved command:
`oberth run resume <run> --step <step> --pod-uid <pod> --hold-generation <generation>`.
After each rerun read a fresh hold list for pod_uid and hold_generation.
Failure reholds in the same run and Pod.
Never commit or push between live fixes.
Capture/resume stop held-container processes, including exec, restore the delivered
git index and remove stale .git/index.lock. Other .git changes refuse resume.
Check exit_code: exit 1 means failed/refused inspection; lost exec replies are unknown.
A zero inspection exit never resumes the original command or proves its fix.
Missing original command exits are unknown.
Do not abandon before resuming.
Release ends assistance and never reruns:
`oberth run hold release <run> --step <step> --category outside-container`.
Idle holds occupy their Pod and run capacity until TTL expiry. Explicit
-o oberth.assist=1 uses assist.ttl_seconds (default 1800 seconds); default offers use
assist.default_ttl_seconds (shipped as 1800 seconds). remaining_seconds is remaining time;
ttl_seconds is configured. Read expiry.
Running/pending siblings permit resume; pre-patch checkouts qualify if they pass.
Both offer types pause idle TTL during sibling activity, capped at four hours from first failure.
Under 60s left skips the offer. Resume needs command duration plus 1s.
Lists cap remaining time by the earliest native deadline; short budgets refuse:
"native deadline too soon". Accepted reruns finish under native deadlines; failures after expiry
end assistance.
Wait for native receipts. Resume explicitly; fixes/restarts never renew TTL or the cap.
Resolve uncertain resume by generation and receipt.

At the last hold before final resume, keep the complete combined patch inline:
`oberth run patch <run> --json`.
For several holds select `oberth run patch <run> --step <step> --json`. Continue with
`oberth run patch <run> --sha256 <digest> --byte-offset <next> --json` using the same step.
Sealed patches survive restart until collection/native loss. Keep a copy; compare its
sha256 against the final run_get patch_digest from `oberth run get <run> --json`;
apply and verify at base_commit.
Never mix digests or partial patches; stop on refusal. Show the complete patch to the person for
review before committing. Make ONE fix commit; RF: -o oberth.run=1.
An assisted run is never promotion evidence.
Fix live in the held step; resume to learn whether the fix works; then
commit the fix and push unassisted.
assist_count counts attempted interventions, including no-exec resume and unknown dispatch.
Refusals without rerun dispatch count zero. Revert the binary change before release.
Use a passed unassisted run for the exact commit.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Resumed runs never promote; zero assist_count alone is insufficient.
Uplink promotion requires uplinks_may_promote: true in default-branch
.oberth/promotion.yaml. Ask an administrator to promote the refused commit or enable that policy.
Use the printed command; never bypass policy. Confirm publication.
