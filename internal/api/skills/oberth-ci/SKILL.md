---
name: oberth-ci
description: Follow CI and repair holds; promote exact unassisted evidence.
metadata:
  version: {{server-version}}
---
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; release needs exact consent.
Reuse that action's consent.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs.
Argo runs CI; Tasks only observe.

Open [display](references/display.md) once before reporting the first run fact.
Open [fix](references/fix-resume.md) only before handling a held notice.
Open [patch](references/patch.md) before the last hold's final resume and commit.
Open [retry](references/retry.md) only when the next line names run_resume.
Open [hold details](references/hold-details.md) for stale passes, counts, deadlines,
arming/input refusals or missing receipts.
Open [recovery](references/observe.md) only for gaps, deadlines, cancellation, lost
replies, restarts/upgrades, host/protocol trouble, notices or event/issue reads.
Reuse evidence; no reference needs rereading.

With consent:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1`.
Without oberth.run or oberth.resume the push is parked and creates no run.
Held-step assistance is enabled for eligible branch runs by default; oberth.assist=0 opts out.
Fix/commit; follow the server's resume advice for `-o oberth.resume=1`;
otherwise use `-o oberth.run=1`.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep it.
-o oberth.agent=lane or OBERTH_AGENT
Review/waiting/close/release/delete/merge ends it; reads never renew.
After pushing, resolve the receipt to its exact run ID. Before notices attach one run_wait
with until finished: `run_wait {"id":"11111111","until":"finished"}`.
For assisted runs attach holds with after_task naming the finished observer:
`run_wait {"id":"11111111","until":"held","after_task":"<finished-task-id>"}`.
Reattach unfinished holds with the previous after_task. Initial coverage includes
all retained notices, even released holds; notices grant no inspection access.
Hosts retain handles, honor bridge pollIntervalMs, stop at terminal state and deliver results once.
Only the finished observer announces the verdict.
Decline, no answer, release and TTL never cancel finished observation.
Never use a global event-ID set or cursor loop for CI.

After finished observation, read run_get; if cancelled, show who cancelled and stop
without fixing code or rerunning. Read `run_get {"id":"11111111"}` once and reuse it.
Do not call commit_status or run_get after each wait or hold notice.
An assisted run is never promotion evidence.
Follow the server's next line; advice never starts a retry.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Otherwise read failure.retry_hint.action:
rerun: run_rerun once per code change, after consent: `run_rerun {"id":"11111111"}`.
If it again asks for rerun, show the reason, then stop and tell the person.
none: read run_logs for failed_step and retry_hint.detail:
`run_logs {"id":"11111111","step":"test"}`; if the logs show a code fault, fix locally, obtain
commit/push consent and follow terminal retry. Otherwise show the reason, detail and log lines
to the person and stop.
wait (with after), retry_publication, or an unknown hint: show the reason and hint, then stop;
do not take an automatic action.

With exact-SHA/destination consent:
`promote {"repo":"origin/team/widget","sha":"1111111111111111111111111111111111111111"}`.
Uplink promotion requires uplinks_may_promote: true in default-branch .oberth/promotion.yaml.
On refusal, ask an administrator to promote the exact commit with the printed command or enable
policy. Never bypass it through a direct default-branch push.
Use a passed unassisted run for the exact commit. Observe receipt:
`promote_status {"id":"11111111"}` through its successor/publication outcome;
keep run observers independent. Confirm delivery with publication_list;
a passed test alone is not delivery. object_sha is accepted; commit_sha is tested.
