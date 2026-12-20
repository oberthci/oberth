# CI without MCP Tasks

MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.

Use verified CLI/profile from setup.
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; reuse consent for the same action.
Background `oberth run wait <run>`; reattach on timeout.
Exit 1: failed/cancelled run.

Live repair:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 -o oberth.assist=1`.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep claims.
OBERTH_AGENT sets oberth.agent; review/waiting/close, release, deletion or merge ends claims.
Assistance is on for eligible branch runs by default; -o oberth.assist=0 opts out.
Without oberth.run/oberth.resume, pushes park. Use the receipt's exact run ID.
Keep finished watch. `oberth run wait <run> --until held` for holds.
Next: `oberth run wait <run> --until held --after-holds '[]'`; copy its printed keys.
`oberth run hold list <run>` shows actionable/detail/remedy, including blocked holds.
Held waits require resume readiness; siblings may run. Follow remedies.
Use step names exactly as listed, never templates.
Failure: `oberth log <run> <step> --tail --pattern <pattern>`.
Held logs end; `oberth log <run> <step> --follow` waits. Tails print a failure search.
Default: pusher/administrator.
Exec may fix eligible held branch runs under current authority and secret-route guards.
Reuse assisted push consent; review the current step, argv and timeout:
`oberth run hold exec <run> --step <step> --argv '["pwd"]'`.
`oberth run hold exec <run> --stdin`: 65536 bytes/60s max; MCP string; older helpers refuse.
Mv a sibling temporary file over source. Never change mounts or replay uncertain exec.
Step identity/mounts; outputs can change.
Never print secrets, credential files or the environment during assistance; accept all refusals.
Resume:
`oberth run resume <run> --step <step> --pod-uid <pod> --hold-generation <generation>`.
Repeat: fresh hold list for pod_uid/hold_generation.
Failure reholds run and Pod.
Holds deny or undo Git writes. Status, diff, log and show are allowed.
Source holds: one exec at a time; patch reads refuse during exec. Exec stops its group;
Git rollback also stops processes started by that exec and returns a refusal.
Never commit or push between live fixes.
Capture/resume stop held-container processes, including exec, undo exec Git edits,
restore the delivered index, remove stale .git/index.lock. Other .git edits refuse resume.
Read exit_code: 1 means failed/refused inspection; lost replies are unknown.
A zero inspection exit never resumes the original command or proves a fix.
Do not abandon before resuming.
Release never reruns:
`oberth run hold release <run> --step <step> --category outside-container`.
Holds use Pod/run capacity until TTL expiry. Explicit
-o oberth.assist=1 uses assist.ttl_seconds (default 1800 seconds); default offers use
assist.default_ttl_seconds (shipped as 1800 seconds). remaining_seconds is remaining time;
Read expiry; seconds_after_open is set.
Siblings may run; old checkouts do not validate the final patch.
Both offers pause idle TTL for siblings, capped at 4h from first failure.
Under 60s left skips the offer. Resume needs command duration plus 1s.
Lists cap time by the earliest native deadline. Short holds refuse "native deadline too soon".
Reruns honor native deadlines; failures after expiry end assistance.
Exec skips sibling receipt lag; bounded status reads.
Wait for native receipts. Resume explicitly; fixes/restarts keep TTL and cap.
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
