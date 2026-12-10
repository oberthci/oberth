# Live held-step repair

Held-step assistance is enabled for eligible branch runs by default
under assist and secret-route guards; -o oberth.assist=0 opts out.
Never print secrets, credential files or the environment during assistance.
No observer, form, retry advice or inspection starts a rerun.

## Live repair

On notices read availability: `run_hold_list {"id":"11111111"}`.
Ended holds are history. Read actionable, detail, remedy.
Wait-until-held needs resume readiness; read the failure in run_logs.
Use exact names. Default offers: pusher or administrator.
Accept refusal/remedy; never bypass through exec. Ask the operator to restore refused
pods/exec access. Failed lookup is not an empty list.

Review step, argv, timeout. Consent does not bind an old Pod UID.
Pod-only consent requires a new decision for a replacement.
Exec may fix eligible held branch runs under current authority and secret-route guards.
With consent:
`run_hold_exec {"id":"11111111","step":"test","argv":["pwd"]}`.
Read-only source: write a sibling temp file, then mv it. Never change mount permissions.
Generators: first run cat f > f.tmp && mv f.tmp f.
Exec uses step identity/mounts; outputs/holds may change.
Secret-route exclusion does not mean secret-free.
Inspect exit_code: zero never resumes or proves a fix.
Lost replies/missing exits mean unknown.
Never replay an exec after an uncertain reply. Resolve uncertain resume by exact
generation/operation receipt. Helper deadlines bound waiting, not
collection/finalization; native results are authoritative.

Rerun the saved command:
`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`.
Use a fresh hold list after reruns; pod_uid and hold_generation must name the same hold.
Failure holds again: inspect, fix, explicitly resume and repeat in the
same run and native identity. Never commit or push between live fixes.
For an earlier producer, add `"from_step":"gen"`: its armed upstream plan path.
Argo reruns it and dependants in fresh Pods with the combined patch; unrelated passes stay.
If paused, repeat from_step, pod_uid and hold_generation to finish; no retry starts on its own.
Live holds refuse commit. Do not abandon before resuming.
For fixes outside the container, release with run_hold_abandon:
`run_hold_abandon {"id":"11111111","step":"test","category":"outside-container"}`.
Release never reruns.
Capture/resume stop container processes, including exec, restore the delivered
git index and remove stale .git/index.lock; other .git changes refuse resume.

An assisted run is never promotion evidence.
Fix live in the held step; resume to learn whether the fix works; then
commit the fix and push unassisted.
Even on land/* or if a sibling passed.
Before final resume, open [patch review](patch.md); SKILL.md covers RF.
Never replace downloaded input artifacts.

## Statistics

`oberth run hold stats --since 7d --repo origin/a/b --detail`
Totals/repos: `run_hold_stats {"since":"7d"}`.
Captures: sealed patches; missing times/old refusals: unknown. Partial: row cap hit.
Detail lists unrecorded holds, abandon categories, resumes by from_step and unknown savings.
Repeats within 60 s per run/actor/reason/step count once.
