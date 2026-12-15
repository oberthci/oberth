# CI without MCP Tasks

MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.

Use setup's verified absolute CLI/profile.
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; reuse consent for the same concrete action.
Background: `oberth run wait <run>`.
Reattach unfinished waits on timeout.
Exit 1: failed/cancelled run.

For live repair:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 -o oberth.assist=1`.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep claims.
OBERTH_AGENT sets oberth.agent; review/waiting/close, release, deletion or merge ends claims.
Assistance is on for eligible branch runs by default; -o oberth.assist=0 opts out.
Without oberth.run/oberth.resume, pushes park. Use the receipt's exact run ID.
Keep finished observation; use `oberth run wait <run> --until held` for holds.
Next: `oberth run wait <run> --until held --after-holds '[]'`; copy its printed keys.
`oberth run hold list <run>` shows actionable, detail and remedy, including blocked holds.
Held waits require resume readiness; siblings may run. Follow remedies. Use step names exactly as
listed, never templates.
Read failure: `oberth log <run> <step> --tail --pattern <pattern>`.
Held logs end; `oberth log <run> <step> --follow` waits. Tails print a failure search.
Default offers: pusher/administrator.
Exec may fix eligible held branch runs under current authority and secret-route guards.
Reuse assisted push consent; review the current step, argv and timeout:
`oberth run hold exec --id <run> --step <step> --argv '["pwd"]'`.
`oberth run hold exec --stdin`: 65536 bytes/60s max; MCP string; older helpers refuse input.
Write a sibling temporary file and mv over the source. Never change mounts or replay uncertain exec.
Step identity/mounts; commands can change outputs.
Never print secrets, credential files or the environment during assistance; accept all refusals.
Resume saved command:
`oberth run resume <run> --step <step> --pod-uid <pod> --hold-generation <generation>`.
Repeat: read a fresh hold list for pod_uid/hold_generation.
Failure reholds in the same run and Pod.
Never commit or push between live fixes.
Capture/resume stop held-container processes, including exec, restore the delivered
git index and remove stale .git/index.lock. Other .git changes refuse resume.
Check exit_code: exit 1 means failed/refused inspection; lost exec replies are unknown.
A zero inspection exit never resumes the original command or proves its fix.
Missing exits: unknown.
Do not abandon before resuming.
Release never reruns:
`oberth run hold release <run> --step <step> --category outside-container`.
Holds use Pod/run capacity until TTL expiry. Explicit
-o oberth.assist=1 uses assist.ttl_seconds (default 1800 seconds); default offers use
assist.default_ttl_seconds (shipped as 1800 seconds). remaining_seconds is remaining time;
seconds_after_open is configured. Read expiry.
Running/pending siblings permit resume; old checkouts do not validate the final patch.
Both offers pause idle TTL for siblings, capped at four hours from first failure.
Under 60s left skips the offer. Resume needs command duration plus 1s.
Lists cap remaining time by the earliest native deadline; short budgets refuse:
"native deadline too soon". Accepted reruns finish under native deadlines; failures after expiry
end assistance.
Exec ignores sibling receipt lag; bounded status reads.
Wait for native receipts before resume. Resume explicitly; fixes/restarts never renew TTL or the
cap.
Resolve uncertain resume by generation and receipt.

At the last hold before final resume, keep the complete combined patch inline:
`oberth run patch <run> --json`.
For several holds use `oberth run patch <run> --step <step> --json`. Continue with
`oberth run patch <run> --sha256 <digest> --byte-offset <next> --json` using the same step.
Sealed patches: 24h after finish across collection/native loss/restart. Compare
sha256 against the final run_get patch_digest from `oberth run get <run> --json`;
apply and verify at base_commit.
Never mix digests/partial patches. Show the complete patch to the person for
review before committing. Make ONE fix commit; RF: -o oberth.run=1.
An assisted run is never promotion evidence.
Fix live in the held step; resume to learn whether the fix works; then
commit the fix and push unassisted.
assist_count counts attempted interventions, including no-exec resume and unknown dispatch.
Refusals without rerun dispatch count zero. Binary files use the same path and size checks.
Use a passed unassisted run for the exact commit.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Resumed runs never promote; zero assist_count alone is insufficient.
Uplink promotion requires uplinks_may_promote: true in default-branch
.oberth/promotion.yaml. Ask an administrator to promote the refused commit or enable that policy.
Use the printed command; never bypass policy. Confirm publication.
