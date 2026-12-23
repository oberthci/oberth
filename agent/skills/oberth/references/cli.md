# CI without MCP Tasks
JSON refusals: stdout.

MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.

Old client? Run `sh fetch-oberth --force`.

Use verified CLI/profile from setup.
An assisted push is consent for exec and resume in that run.
Ask before commit/push/promote; reuse consent for the same action.

Live repair:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 -o oberth.assist=1`.
Push fix/<id>-slug claims; writes/pushes renew 1h; live runs keep claims.
OBERTH_AGENT sets oberth.agent; close, release, deletion or merge ends claims.
Assistance is on for eligible branch runs by default; -o oberth.assist=0 opts out.
Without oberth.run/oberth.resume, pushes park. Follow `next:` with the exact receipt run ID.
Without Tasks or channels, start one host background command for the next hold or run end:
`oberth run wait <run> --until held --after-holds '[]'`.
Host pushes completion; immediately background the printed next wait with its keys;
reattach on timeout. Never poll or sleep. Exit 1: failed/cancelled run.
Claim, fix, test and resume each hold inside its window:
`oberth run hold claim <run> <step> --hold-generation <generation>`.
`oberth run hold list <run>` shows actionable, detail and remedy, including blocked holds.
Use steps exactly as listed; held waits need resume readiness.
Failure: `oberth log <run> <step> --tail --pattern <pattern>`.
`oberth log <run> <step> --follow` waits.
Exec may fix eligible held branch runs under current authority and secret-route guards.
Reuse assisted push consent; review the current step, argv and timeout:
`oberth run hold exec <run> --step <step> --argv '["pwd"]'`.
`oberth run hold exec <run> --stdin`: 65536 bytes/60s max; MCP string; older helpers refuse.
Mv a sibling temporary file over source; keep mounts/identity. Outputs can change.
Never print secrets, credential files or the environment during assistance.
Resume:
`oberth run resume <run> --step <step> --pod-uid <pod> --hold-generation <generation>`.
Use fresh hold list for pod_uid/hold_generation. Failure reholds run and Pod.
Holds deny or undo Git writes. Status, diff, log and show are allowed.
Source holds serialize exec; patch reads refuse during exec. Exec stops its group;
Git rollback stops that exec's processes and refuses.
Or commit a descendant, push without a run using a park-on-push key, then add its full SHA
after the run ID on resume. Keep the branch; omit patch and upstream retry options.
Capture/resume stop held processes, undo exec Git edits, restore the delivered index,
remove stale .git/index.lock. Other .git edits refuse resume.
exit_code 1: failed/refused. Lost reply: unknown; never replay exec.
A zero inspection exit never resumes the original command or proves a fix.
Do not abandon before resuming.
Release never reruns:
`oberth run hold release <run> --step <step> --category outside-container`.
Holds use Pod/run capacity until TTL expiry.
-o oberth.assist=1 uses assist.ttl_seconds (default 1800 seconds).
Default offers use assist.default_ttl_seconds (shipped as 1800 seconds).
Read expiry; remaining_seconds is time left; seconds_after_open is set.
Running/pending siblings permit resume; old checkouts cannot validate the final patch.
Only server waits pause idle time, capped at 4h from first failure.
Under 60s left skips the offer. Resume needs command duration +1s.
Lists cap time by the earliest native deadline. Short holds refuse "native deadline too soon".
Reruns honor native deadlines; expiry ends assist.
Wait for native receipts; fixes/restarts keep TTL and cap.
Resolve uncertain resume by generation and receipt.

At the last hold before final resume, keep the complete combined patch inline:
`oberth run patch <run> --json`.
For several holds use `oberth run patch <run> --step <step> --json`. Continue with
`oberth run patch <run> --sha256 <digest> --byte-offset <next> --json` using the same step.
Sealed patches last 24h across finish/collection/native loss/restart. Compare
sha256 against the final run_get patch_digest from `oberth run get <run> --json`;
apply and verify at base_commit.
Never mix digests/partial patches. Show the complete patch to the person for
review before committing. Make ONE fix commit; RF: -o oberth.run=1.
An assisted run is never promotion evidence.
Fix live in the held step for workspace repairs, resume to verify, then commit the fix
and push unassisted.
assist_count counts attempted interventions, including no-exec resume and unknown dispatch.
Refusals without rerun dispatch count zero. Binary files share path and size checks.
Use a passed unassisted run for the exact commit.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Resumed runs never promote; zero assist_count alone is insufficient.
Uplink promotion requires uplinks_may_promote: true in default-branch
.oberth/promotion.yaml. Ask an administrator to promote the refused commit or enable that policy.
Use printed command; never bypass policy. Confirm publication.
