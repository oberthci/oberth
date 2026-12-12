---
name: oberth-ci
description: Follow CI, fix held steps, review one patch and promote exact unassisted evidence.
metadata:
  version: {{server-version}}
---
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; release needs exact consent.
Reuse consent for that concrete action.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the component/remedy; keep observing live runs.
Maintenance needs explicit target/change authorization after reviewing active runs.
Argo runs CI; Tasks only observe.

Open [display](references/display.md) once before reporting the first run fact.
Open [fix/resume](references/fix-resume.md) only before handling a held notice.
Open [patch review](references/patch.md) before the last hold's final resume and its local commit.
Open [terminal-failure retry](references/retry.md) only when the next line names run_resume.
Open [hold details](references/hold-details.md) only for stale passes, counts, TTL/native deadlines,
arming/input refusals or missing receipts.
Open [observation recovery](references/observe.md) only for gaps, deadlines, cancellation, lost
replies, restarts/upgrades, host/protocol trouble, undrained terminal notices or event/issue reads.
Reuse evidence; no reference needs rereading.

Request CI with consent:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1`.
Without oberth.run or oberth.resume the push is parked and creates no run.
Held-step assistance is enabled for eligible branch runs by default; oberth.assist=0 opts out.
Fix/commit, then follow the server's resume advice for `-o oberth.resume=1`;
otherwise use `-o oberth.run=1`.
Resolve each push receipt to its exact run ID. Before notices attach one run_wait until finished:
`run_wait {"id":"11111111","until":"finished"}`.
For assisted runs attach holds with after_task naming the finished observer:
`run_wait {"id":"11111111","until":"held","after_task":"<finished-task-id>"}`.
Before notices reattach unfinished hold coverage with its previous handle in after_task. Initial
coverage includes retained notices, even released holds; a notice grants no inspection access.
Hosts retain handles, honor pollIntervalMs, stop at terminal state and deliver each result once.
The bridge enforces intervals. Only the finished observer announces the verdict.
Decline, no answer, release and TTL never cancel finished observation.
Never use a global event-ID set or cursor loop for CI.

After finished observation read `run_get {"id":"11111111"}` once and reuse it. If cancelled,
show who cancelled and stop without fixing code or rerunning.
Do not call commit_status or run_get after each wait or hold notice.
An assisted run is never promotion evidence.
Follow the server's next line; advice never starts a retry.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
No offered next action: read failure.retry_hint.action:
rerun: run_rerun once per code change, after consent: `run_rerun {"id":"11111111"}`.
If rerun is requested again, show the reason and stop.
none: read run_logs for failed_step and retry_hint.detail:
`run_logs {"id":"11111111","step":"test"}`; if the logs show a code fault, fix locally, obtain
commit/push consent and follow terminal retry. Otherwise show the reason, detail and log lines
to the person and stop.
wait (with after), retry_publication, or an unknown hint: show the reason and hint, then stop;
do not take an automatic action.

After exact-SHA/destination consent use
`promote {"repo":"origin/team/widget","sha":"1111111111111111111111111111111111111111"}`.
Uplink promotion requires uplinks_may_promote: true in default-branch .oberth/promotion.yaml.
On refusal, ask an administrator to promote that exact commit with the printed command or enable
the policy on the default branch. Never bypass it through a direct default-branch push.
Use a passed unassisted run for the exact commit. Observe the receipt:
`promote_status {"id":"11111111"}` through its existing successor and publication outcome;
keep run observers independent. Confirm delivery with publication_list;
a passed test alone is not delivery. object_sha is accepted; commit_sha is tested.
