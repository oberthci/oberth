# Live held-step repair

Held-step assistance is enabled for eligible branch runs by default
under assist and secret-route guards; -o oberth.assist=0 opts out.
Never print secrets, credential files or the environment during assistance.
No observer, form, retry advice or inspection starts a rerun.

## Repair

Read run_hold_list for current availability: `run_hold_list {"id":"11111111"}`.
Ended holds are history; blocked may show. Read actionable, detail, remedy.
Wait-until-held needs resume readiness; read the failure in run_logs.
Use names exactly as listed. Default offers: pusher or administrator.
Accept refusal/remedy; never bypass through exec. Ask an operator to restore
pods/exec access. Failed lookup is not an empty list.

Read step, argv, timeout. Consent does not bind a previously displayed Pod UID.
For Pod-only consent, do not dispatch against a replacement; obtain a current-step decision first.
Exec may fix eligible held branch runs under current authority and secret-route guards.
With consent, use run_hold_exec:
`run_hold_exec {"id":"11111111","step":"test","argv":["pwd"]}`.
Read-only source: write a sibling temporary file, then mv over it. Never change mount permissions.
Generators: first run cat f > f.tmp && mv f.tmp f.
Exec uses step identity/mounts.
Secret-route exclusion does not mean secret-free.
Check inspection exit_code: zero never resumes the original command or proves a fix.
Lost replies/exits: unknown.
Never replay an exec after an uncertain reply. Resolve uncertain resume by exact
generation/operation receipt. Helper deadlines bound waiting, not
collection/finalization; native results decide.

Rerun command:
`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`.
Use a fresh hold list after reruns; match pod_uid and hold_generation.
Failure holds again: inspect, fix, explicitly resume and repeat in the
same run and native identity. Never commit or push between live fixes.
Add `"from_step":"gen"` for an armed upstream plan path.
Rerun it and dependants in fresh Pods with the combined patch; unrelated passes stay.
Cleanup waits up to 5s.
If paused, repeat from_step, pod_uid and hold_generation; no retry starts on its own.
Live holds refuse commit. Do not abandon before resuming.
Patch-only holds refuse exec. Submit a reviewed /work/src diff in run_resume.patch; omit to rerun.
Normal mounts remain.
Abandon only when the fix needs a change outside the container; release with run_hold_abandon:
`run_hold_abandon {"id":"11111111","step":"test","category":"outside-container"}`.
Release never reruns.
Ordinary capture/resume stop held-container processes, including exec, restore the delivered
git index and remove stale .git/index.lock; other .git changes refuse resume.

An assisted run is never promotion evidence.
Fix live in the held step; resume to learn whether the fix works; then
commit the fix and push unassisted.
Even on land/* or if a sibling passed.
Before final resume, open [patch review](patch.md); SKILL.md covers RF.
Never replace downloaded input artifacts.

## Stats

`oberth run hold stats --since 7d --repo origin/a/b --detail`
Totals/repos: `run_hold_stats {"since":"7d"}`.
Captures: sealed patches; missing facts: unknown. Partial: row cap.
Detail: unrecorded holds, abandon categories, from_step resumes, unknown savings.
Repeats within 60 s per run/actor/reason/step count once.
