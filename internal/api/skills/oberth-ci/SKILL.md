---
name: oberth-ci
description: Follow CI and repair holds; promote exact unassisted evidence.
metadata:
  version: {{server-version}}
---
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; release needs exact consent. Reuse that action's consent.
Not ready never permits upgrade, rollback or restart.
Inspect component/remedy; observe runs.
Review runs; authorize maintenance target/changes.
Argo runs CI; Tasks only observe.

For :push throughout these references, use existing reads, issue_get/issue_append on your live
claim,
run_hold_list/run_hold_exec/run_resume/run_patch on your own holds and Git for terminal retries;
ask an operator for all other actions, including rerun, hold abandon, promote, release and close.

[display](references/display.md) once before reporting the first run fact.
[fix](references/fix-resume.md) only before handling a held notice.
[patch](references/patch.md) before the last hold's final resume and commit.
[retry](references/retry.md) only when the next line names run_resume or oberth.resume=1.
[hold details](references/hold-details.md) for stale passes, counts, deadlines,
arming/input refusals or missing receipts.
[recovery](references/observe.md) only for gaps, deadlines, cancellation, lost
replies, restarts/upgrades, host/protocol trouble, notices or event/issue reads.
Reuse evidence; no reference needs rereading.

With consent:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1`.
Without oberth.run/oberth.resume, pushes park without a run.
Held-step assistance is enabled for eligible branch runs by default; oberth.assist=0 opts out.
Fix/commit; follow the server's resume advice:
`git push oberth HEAD -o oberth.resume=1`; otherwise `git push oberth HEAD -o oberth.run=1`.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep it.
-o oberth.agent=lane or OBERTH_AGENT
Review/waiting/close/release/delete/merge ends it; reads never renew.
After pushing, resolve the receipt to its exact run ID. Before notices attach run_wait
until finished: `run_wait {"id":"11111111","until":"finished"}`.
For assisted runs, after_task names the finished observer:
`run_wait {"id":"11111111","until":"held","after_task":"<finished-task-id>"}`.
Reattach unfinished holds with previous after_task. Initially include all retained/released
notices; they grant no inspection access.
Hosts keep handles, honor pollIntervalMs, stop at terminal, deliver once.
Only the finished observer announces the verdict.
Decline, no answer, release and TTL never cancel finished observation.
Never use a global event-ID set or cursor loop for CI.

After finished observation, read `run_get {"id":"11111111"}` once; reuse it.
If cancelled, show who cancelled and stop without fixing code or rerunning.
Do not call commit_status or run_get after each wait or hold notice.
An assisted run is never promotion evidence.
Follow next; advice never starts a retry.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Otherwise read failure.retry_hint.action:
rerun: run_rerun once per code change, after consent: `run_rerun {"id":"11111111"}`.
If rerun repeats, show the reason, then stop and tell the person.
none: read failed_step logs and retry_hint.detail:
`run_logs {"id":"11111111","step":"test"}`; code fault: fix locally, obtain commit/push consent
and follow terminal retry. Otherwise show reason/detail/log lines to the person and stop.
wait (with after), retry_publication, unknown hint: show reason/hint and stop; never act
automatically.

With exact SHA/destination consent:
`promote {"repo":"origin/team/widget","sha":"1111111111111111111111111111111111111111"}`.
Uplink promotion requires uplinks_may_promote: true in default-branch .oberth/promotion.yaml.
On refusal, ask an administrator to promote that commit with the printed command or enable policy.
Never bypass via direct default-branch push.
Use a passed unassisted run for the exact commit. Observe receipt:
`promote_status {"id":"11111111"}` through its successor/publication outcome;
Keep run observers independent. Confirm delivery with publication_list; tests alone are not
delivery.
object_sha accepted; commit_sha tested.
