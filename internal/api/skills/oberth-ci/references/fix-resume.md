# Live held-step repair

Held-step assistance is enabled for eligible branch runs by default
under assist and secret-route guards; -o oberth.assist=0 opts out.
Never print secrets, credential files or the environment during assistance.
No observer, form, retry advice or inspection starts a rerun.

## Live repair

On each notice read run_hold_list for current availability: `run_hold_list {"id":"11111111"}`.
Ended holds are history; blocked holds may show. Read actionable, detail, remedy.
Wait-until-held needs resume readiness; read run_logs for the original failure.
Use listed names, not templates. Default offers permit pusher or administrator.
Accept refusals/remedies; never bypass via exec. For pods/exec refusals, ask the operator
to restore run-namespace access. Failed lookup is not an empty list.

Review step, argv and timeout. Consent does not bind a previously displayed Pod UID.
If consent names only that Pod, do not dispatch against a replacement; obtain a current-step
decision first. After consent, fix in the held step with run_hold_exec.
Source files are read-only. Before an in-place generator, copy each target to a writable
sibling, then mv over the source. Regenerate index.json:
`run_hold_exec {"id":"11111111","step":"test","argv":["sh","-c","cat index.json > index.json.tmp && mv index.json.tmp index.json && python3 generate.py"]}`.
Never change mount permissions.
Inspection uses step identity/mounts and can change outputs or its hold.
Secret-route exclusion does not certify other content secret-free.
Check exit_code even on success. Zero never resumes or proves a fix.
A lost exec reply or missing original container exit metadata means unknown.
Never replay an exec after an uncertain reply. Resolve uncertain resume by exact
generation/operation receipt
before another request. Helper deadlines bound waiting, not collection/finalization; native
results are authoritative.

Explicitly rerun saved command:
`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`.
After each rerun, refresh holds; take pod_uid and hold_generation from the same hold.
Failure holds at the next generation: inspect, fix, explicitly resume and repeat in the
same run, tested C, native identity and Pod. Never commit or push between live fixes.
Live holds refuse commit. Do not abandon before resume; abandon ends assistance.
For holds you won't fix, release with run_hold_abandon before expiry:
`run_hold_abandon {"id":"11111111","step":"test"}`. Release never reruns.
Capture/resume stop held-container processes, including exec, restore the delivered
git index and remove stale .git/index.lock; other .git changes refuse resume.

Assisted and resumed runs are never evidence. Before the last hold's final resume, open
[patch review](patch.md); after reviewing and committing its patch, return to SKILL.md for RF.
Do not replace downloaded input artifacts during inspection.

## Statistics

`oberth run hold stats --since 7d --repo origin/team/widget --detail`
`run_hold_stats {"since":"7d"}`: totals, repos, estimates, rules.
`unrecorded_hold_reasons`: gaps; offers stay unknown.
Unknown savings: `--detail` names each recorded cause and its count.
Captures: sealed patches; missing times/earlier refusals: unknown.
Partial: row cap. Repeats: once/60s/run/actor/reason/step.
