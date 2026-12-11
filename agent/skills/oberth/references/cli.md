# CI without MCP Tasks

MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.

Use the verified absolute CLI and joined profile from setup.
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; reuse consent for the same concrete action.
Keep `oberth run wait <run>` active in a background shell; use `oberth log <run>` for live logs.
Observe without repeated snapshots. A timeout ends only the wait; reattach if unfinished.
Exit 1 includes failed/cancelled runs.

For live repair:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 -o oberth.assist=1`.
Assistance is on for eligible branch runs by default; -o oberth.assist=0 opts out.
Without oberth.run or oberth.resume the push is parked. Use the receipt's exact run ID.
Keep finished observation; also use `oberth run wait <run> --until held` for holds.
Read `oberth run hold list <run>` for actionable, detail and remedy; blocked holds may stay visible.
Wait-until-held requires resume readiness. Holds can resume while siblings run. Follow current
refusals and remedies. Use step names exactly as listed, never templates.
Read the failure: `oberth log <run> <step> --tail --pattern <pattern>`.
Default offers: pusher or administrator. Accept refusals and remedies.
Exec may fix eligible held branch runs under current authority and secret-route guards.
Reuse assisted push consent; review the current step, argv and timeout:
`oberth run hold exec --id <run> --step <step> --argv '["pwd"]'`.
Exec has no stdin; use shell argv for redirection. Source files are read-only: write a
sibling temporary file, then mv it over the source. Never change mount permissions or replay an
uncertain exec. Commands use step identity and mounts; they can change outputs.
Never print secrets, credential files or the environment during assistance; accept all refusals.
Resume saved command:
`oberth run resume <run> --step <step> --pod-uid <pod> --hold-generation <generation>`.
Read a fresh hold list after each rerun for pod_uid and hold_generation.
Failure reholds in the same run and Pod.
Never commit or push between live fixes.
Capture/resume stop all held-container processes, including exec sessions, restore the delivered
git index and remove stale .git/index.lock. Other .git changes refuse resume.
Check exit_code: CLI exit 1 means inspection failed/refused; lost exec replies are unknown.
A zero inspection exit never resumes the original command or proves its fix.
Missing original command exits are unknown.
Do not abandon before resuming.
Release ends assistance and never reruns:
`oberth run hold release <run> --step <step> --category outside-container`.
Idle holds occupy their Pod and run capacity until TTL expiry. Explicit
-o oberth.assist=1 uses assist.ttl_seconds (default 1800 seconds); default offers use
assist.default_ttl_seconds (shipped as 1800 seconds). remaining_seconds is remaining time;
ttl_seconds is configured. Read expiry.
Pending or running siblings permit live resume; pre-patch checkouts are qualified if they pass.
Both offer types pause idle TTL during sibling activity, capped at four hours from first failure.
Under 60s left skips the offer. Resume needs command duration plus 1s.
Lists cap remaining time by the earliest native deadline; short budgets refuse with
"native deadline too soon". Accepted reruns finish under native deadlines; failures after expiry
end assistance.
Native receipts must settle. Resume explicitly; fixes/restarts never renew TTL or the cap.
Resolve uncertain resume by generation and receipt.

At the last hold before final resume, keep the complete combined patch inline:
`oberth run patch <run> --json`.
Select a hold with `oberth run patch <run> --step <step> --json` if several exist. Continue with
`oberth run patch <run> --sha256 <digest> --byte-offset <next> --json` using the same step.
Sealed patches survive restart until collection/native loss. Keep a copy. Compare its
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
