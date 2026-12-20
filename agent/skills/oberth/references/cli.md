# CI without MCP Tasks

MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.

## Lease exceptions
CLI repository and CI work and Git clone, fetch and push book leases automatically.
Browser sessions using an agent uplink book automatically. Operator browser sessions need no lease.
An interrupted CLI command stays visible for up to 15 minutes after its last covered request.
Help, version, catalogue, local `whoami`, `init`, `validate` and local file checks need no lease.
So do `join`, `renew`, invite and uplink administration, installation status and diagnostics,
install, upgrade, rollback, backup, backup verification, restore, restore-database, unseal and
removal of access, repository keys, upstreams or workflow capabilities. Build and backup
identities retain their existing authorization without agent leases.
Upgrade the server first, then use the verified fetcher to install the matching client.
Repoint version-pinned helpers and reconnect tools and channel. To share one roster row when
several agents use the same profile and label, set the same `OBERTH_AGENT_SESSION` for both of an
agent's bridges. Use 16–64 ASCII letters, digits, underscores or hyphens.

Use verified CLI/profile from setup.
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; reuse consent for the same concrete action.
Background `oberth run wait <run>`; reattach on timeout.
Exit 1: failed/cancelled run.

Live repair:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 -o oberth.assist=1`.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep claims.
OBERTH_AGENT sets oberth.agent; review/waiting/close, release, deletion or merge ends claims.
Assistance is on for eligible branch runs by default; -o oberth.assist=0 opts out.
Without oberth.run/oberth.resume, pushes park. Follow `next:` with the receipt's exact run ID.
Next: `oberth run wait <run> --until held --after-holds '[]'`; copy its printed keys.
`oberth run hold list <run>` shows actionable, detail and remedy, including blocked holds.
Held waits need resume readiness. Use step names exactly as listed.
Failure: `oberth log <run> <step> --tail --pattern <pattern>`.
Held logs offer exec or patch. `oberth log <run> <step> --follow` waits.
Default: pusher/administrator.
Exec may fix eligible held branch runs under current authority and secret-route guards.
Reuse assisted push consent; review the current step, argv and timeout:
`oberth run hold exec <run> --step <step> --argv '["pwd"]'`.
`oberth run hold exec <run> --stdin`: 65536 bytes/60s max; MCP string; older helpers refuse.
Mv a sibling temporary file over source. Keep mounts/identity; outputs can change.
Never print secrets, credential files or the environment during assistance.
Resume:
`oberth run resume <run> --step <step> --pod-uid <pod> --hold-generation <generation>`.
Repeat: fresh hold list for pod_uid/hold_generation.
Failure reholds run and Pod.
Holds deny or undo Git writes. Status, diff, log and show are allowed.
Source holds: one exec at a time; patch reads refuse during exec. Exec stops its group;
Git rollback also stops processes started by that exec and returns a refusal.
Or commit a descendant, push without a run using a park-on-push key, then add its full SHA
after the run ID on resume. Use the original branch; omit patch and upstream retry options.
Capture/resume stop held-container processes, including exec, undo exec Git edits,
restore the delivered index, remove stale .git/index.lock. Other .git edits refuse resume.
Read exit_code: 1 is failed/refused. Lost reply: unknown; never replay an uncertain exec.
A zero inspection exit never resumes the original command or proves a fix.
Do not abandon before resuming.
Release never reruns:
`oberth run hold release <run> --step <step> --category outside-container`.
Holds use Pod/run capacity until TTL expiry.
-o oberth.assist=1 uses assist.ttl_seconds (default 1800 seconds).
Default offers use assist.default_ttl_seconds (shipped as 1800 seconds).
Read expiry; remaining_seconds is time left; seconds_after_open is set.
Running/pending siblings permit resume; old checkouts do not validate the final patch.
Only server waits pause idle time, capped at 4h from first failure.
Under 60s left skips the offer. Resume needs command duration plus 1s.
Lists cap time by the earliest native deadline. Short holds refuse "native deadline too soon".
Reruns honor native deadlines; expiry ends assistance.
Exec skips sibling receipt lag; bounded status reads.
Wait for native receipts. Fixes/restarts keep TTL and cap.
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
Fix live in the held step for workspace repairs, resume to verify, then commit the fix
and push unassisted.
assist_count counts attempted interventions, including no-exec resume and unknown dispatch.
Refusals without rerun dispatch count zero. Binary files use the same path and size checks.
Use a passed unassisted run for the exact commit.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Resumed runs never promote; zero assist_count alone is insufficient.
Uplink promotion requires uplinks_may_promote: true in default-branch
.oberth/promotion.yaml. Ask an administrator to promote the refused commit or enable that policy.
Use the printed command; never bypass policy. Confirm publication.
