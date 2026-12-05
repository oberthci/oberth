# Live held-step repair

Held-step assistance is enabled for eligible branch runs by default
under the assist and secret-route guards; -o oberth.assist=0 opts out.
Never print secrets, credential files or the environment during assistance.
No observer, form, retry advice or successful inspection starts a rerun.

## Live repair

For each notice read run_hold_list for current availability: `run_hold_list {"id":"11111111"}`.
Ended holds are historical. Read actionable, detail and remedy; blocked holds may remain visible.
Wait-until-held requires resume readiness. Read run_logs for the exact step's original failure.
Use names exactly as listed, never template names. Default offers permit the pusher or an
administrator. Accept every refusal and remedy; never bypass through exec. For pods/exec refusals,
ask the operator to restore access in the run namespace. Failed lookup is not an empty hold list.
Current helper receipts govern visibility, even with delayed readiness probes.

Review the current step, argv and timeout. Consent does not bind a previously displayed Pod UID.
If consent names only that Pod, do not dispatch against a replacement; obtain a current-step
decision first. After consent, fix in the held step with run_hold_exec:
`run_hold_exec {"id":"11111111","step":"test","argv":["pwd"]}`.
Source files are read-only: write a sibling temporary file, then mv it over the source; never
write in place or change mount permissions. Use explicit shell argv for redirection.
Inspection uses the step's identity and mounts; it can change outputs or its own hold.
Secret-route exclusion does not certify other readable content secret-free.
Check inspection exit_code even on tool success. A zero inspection exit never resumes the
original command or proves its fix. A lost exec reply means unknown, never success.
Missing original container exit metadata is unknown.
Never replay an exec after an uncertain reply. Resolve uncertain resume by exact generation and
operation receipt before another request. The helper's deadline bounds its wait, not collection
or finalization; the native run result remains authoritative.

Explicitly rerun the saved authored command:
`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`.
Use a fresh hold list after each rerun; take pod_uid and hold_generation from the same hold.
Failure holds again at the next generation: inspect, fix, explicitly resume and repeat in the
same run, tested C, native identity and Pod. Never commit or push between live fixes.
Live holds refuse a commit argument. Do not abandon before resuming; abandon ends assistance.
For holds you will not fix, release with run_hold_abandon rather than waiting for expiry:
`run_hold_abandon {"id":"11111111","step":"test"}`. Release never reruns.
Capture and resume stop all held-container processes, including exec sessions, restore the
delivered git index and remove stale .git/index.lock; other .git changes make resume refuse.

Assisted and resumed runs are never evidence. Before the last hold's final resume, open
[patch review](patch.md); after reviewing and committing its patch, return to SKILL.md for RF.
Do not replace downloaded input artifacts during inspection.
