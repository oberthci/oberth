# Live held-step repair

Held-step assistance is enabled for eligible branch runs by default
under assist and secret-route guards; -o oberth.assist=0 opts out.
Never print secrets, credential files or the environment during assistance.
No observer, form, retry advice or inspection starts a rerun.

## Live repair

On each notice read run_hold_list for current availability: `run_hold_list {"id":"11111111"}`.
Ended holds are history; blocked holds may show. Read actionable, detail, remedy.
Wait-until-held needs resume readiness; read run_logs for the original failure.
Use names exactly as listed, not templates. Default offers permit pusher or administrator.
Accept every refusal/remedy; never bypass through exec. For pods/exec refusals, ask the operator
to restore run-namespace access. Failed lookup is not an empty list.

Review step, argv and timeout. Consent does not bind a previously displayed Pod UID.
If consent names only that Pod, do not dispatch against a replacement; obtain a current-step
decision first. After consent, fix in the held step with run_hold_exec:
`run_hold_exec {"id":"11111111","step":"test","argv":["pwd"]}`.
Source files are read-only: write a sibling temporary file, then mv over the source. Never
change mount permissions. In-place generator: first run cat f > f.tmp && mv f.tmp f.
Inspection uses step identity/mounts and can change outputs or its hold.
Secret-route exclusion does not certify other content secret-free.
Check inspection exit_code even on success. Zero never resumes the original command or proves a fix.
A lost exec reply or missing original container exit metadata means unknown.
Never replay an exec after an uncertain reply. Resolve uncertain resume by exact
generation/operation receipt
before another request. Helper deadlines bound waiting, not collection/finalization; native
results are authoritative.

Rerun the saved command:
`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`.
Use a fresh hold list after each rerun; take pod_uid and hold_generation from the same hold.
Failure holds at the next generation: inspect, fix, explicitly resume and repeat in the
same run, tested C, native identity and Pod. Never commit or push between live fixes.
Live holds refuse commit. Do not abandon before resuming; abandon ends assistance.
For holds you won't fix, release with run_hold_abandon before expiry:
`run_hold_abandon {"id":"11111111","step":"test"}`. Release never reruns.
Capture/resume stop held-container processes, including exec, restore the delivered
git index and remove stale .git/index.lock; other .git changes refuse resume.

Assisted and resumed runs are never evidence. Before the last hold's final resume, open
[patch review](patch.md); after reviewing and committing its patch, return to SKILL.md for RF.
Do not replace downloaded input artifacts during inspection.

## Statistics

`oberth run hold stats --since 7d --repo origin/a/b --detail`
Totals, repos, estimates: `run_hold_stats {"since":"7d"}`.
Captures: sealed patches; missing times/old refusals: unknown. Partial: row cap hit.
JSON `covered_through`: oldest fully loaded run start (created time if queued),
or null for an empty cohort. It is not a collection watermark; `partial=false`
means the requested cohort was fully loaded even when no run starts at `since`.
Detail lists causes of unrecorded holds and unknown savings.
Repeats within 60 s per run/actor/reason/step count once.
