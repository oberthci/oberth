# Held-step repair

Use assist and secret-route guards.
Never exec into secret-reading Pods, even read-only.
Never print secrets, credential files or the environment during assistance.
No observer, form, retry advice or inspection starts a rerun.

CLI next hold: copy run wait --until held's printed --after-holds command; it skips
those node:pod:generation keys. MCP retains after_task.
Read run_hold_list for current availability: `run_hold_list {"id":"11111111"}`. Ended holds:
history; blocked may show. Read actionable/detail/remedy. Held waits need resume readiness; see
run_logs. Held CLI logs finish now; --follow waits. Use names exactly as listed. Default offers: pusher/administrator. Accept refusal/remedy;
never bypass through exec. Ask an operator to restore pods/exec access. Failed lookup is not an
empty list.

Read step/argv/timeout. Consent does not bind a previously displayed Pod UID. For Pod-only consent,
do not dispatch against a replacement; obtain a current-step decision first. Exec may fix eligible
held branch runs under current authority and secret-route guards.
Reuse the assisted push consent for exec and resume in this run:
`run_hold_exec {"id":"11111111","step":"test","argv":["pwd"]}`. Read-only source: mv a sibling
temporary file over it. Never change mount permissions. Generators: cat f > f.tmp && mv f.tmp f.
Pipe a patch (MCP: stdin is a string):
```sh
cat fix.patch | oberth run hold exec --id 11111111 --step test --stdin \
  --argv '["git","apply","-"]'
```
Stdin is at most 65536 bytes. Existing write and secret-route guards apply.
Exec: step identity/mounts. Secret-route exclusion does not mean secret-free. Check inspection
exit_code: zero never resumes the original command or proves a fix. Lost replies/exits: unknown.
Never replay an exec after an uncertain reply. Resolve uncertain resume by exact
generation/operation receipt. Helper deadlines bound waiting, not collection/finalization; native
results decide.

Rerun: `run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`. After
reruns use a fresh hold list; match pod_uid/hold_generation. Failure holds again: repeat
inspect/fix/resume in the same run/native identity. Never commit or push between live fixes. Add
`"from_step":"gen"` for an armed upstream plan path. Rerun it and dependants in fresh Pods with the
combined patch; unrelated passes stay. Cleanup waits up to 5s.
If paused, repeat from_step, pod_uid and hold_generation; no retry starts on its own.
Live holds refuse commit. Do not abandon before resuming. Patch-only
holds refuse exec. Submit a reviewed /work/src diff in run_resume.patch; omit to rerun. Normal
mounts remain. Abandon only when the fix needs a change outside the container; release with
run_hold_abandon: `run_hold_abandon {"id":"11111111","step":"test","category":"outside-container"}`.
Release never reruns. Ordinary capture/resume stop held-container processes (including exec),
restore the delivered git index, remove stale .git/index.lock; other .git edits refuse resume.

An assisted run is never promotion evidence. Fix live in the held step; resume to learn whether the
fix works; then commit the fix and push unassisted. Even on land/* or if a sibling passed. Before
final resume, open [patch review](patch.md). Never replace input artifacts.

## Stats

`oberth run hold stats --since 7d --repo origin/a/b --detail`
Totals/repos: `run_hold_stats {"since":"7d"}`.
Captures: sealed patches; missing: unknown. Partial: row cap.
Detail: unrecorded holds, abandon reasons, from_step resumes, unknown waits.
Repeats within 60 s per run/actor/reason/step count once.
