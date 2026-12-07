# Live held-step repair

Held-step assistance is enabled for eligible branch runs by default
under assist and secret-route guards; -o oberth.assist=0 opts out.
Never print secrets, credential files or the environment during assistance.
No observer, form, retry advice or inspection starts a rerun.

## Live repair

On notices read run_hold_list for current availability: `run_hold_list {"id":"11111111"}`.
Ended holds are history; blocked may show. Read actionable, detail, remedy.
Wait-until-held needs resume readiness; read the failure in run_logs.
Use names exactly as listed. Default offers: pusher or administrator.
Accept refusal/remedy; never bypass through exec. Ask the operator to restore refused
run-namespace pods/exec access. Failed lookup is not an empty list.

Review step, argv, timeout. Consent does not bind a previously displayed Pod UID.
For Pod-only consent, do not dispatch against a replacement; obtain a current-step decision first.
With consent, fix in the held step with run_hold_exec:
`run_hold_exec {"id":"11111111","step":"test","argv":["pwd"]}`.
Read-only source: write a sibling temporary file, then mv over it. Never change mount permissions.
Generators: first run cat f > f.tmp && mv f.tmp f.
Exec uses step identity/mounts; outputs/holds may change.
Secret-route exclusion does not mean secret-free.
Check inspection exit_code: zero never resumes the original command or proves a fix.
Lost exec replies/missing original exits mean unknown.
Never replay an exec after an uncertain reply. Resolve uncertain resume by exact
generation/operation receipt before another request. Helper deadlines bound waiting, not
collection/finalization; native results are authoritative.

Rerun the saved command:
`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`.
Use a fresh hold list after reruns; pod_uid and hold_generation must name the same hold.
Failure holds at next generation: inspect, fix, explicitly resume and repeat in the
same run, tested C, native identity and Pod. Never commit or push between live fixes.
Live holds refuse commit. Do not abandon before resuming.
Abandon only when the fix needs a change outside the container; release with run_hold_abandon:
`run_hold_abandon {"id":"11111111","step":"test","category":"outside-container"}`.
Release never reruns.
Capture/resume stop held-container processes, including exec, restore the delivered
git index and remove stale .git/index.lock; other .git changes refuse resume.

Assisted and resumed runs are never evidence. An assisted run is never promotion evidence:
fix live in the held step; resume to learn whether the fix works,
even on land/* or if a sibling passed.
Before the last hold's final resume, open [patch review](patch.md); then
commit the fix and push unassisted for promotion. Return to SKILL.md for RF.
Never replace downloaded input artifacts.

## Statistics

`oberth run hold stats --since 7d --repo origin/a/b --detail`
Totals/repos: `run_hold_stats {"since":"7d"}`.
Captures: sealed patches; missing times/old refusals: unknown. Partial: row cap hit.
Detail lists unrecorded holds, abandon categories and unknown savings.
Repeats within 60 s per run/actor/reason/step count once.
