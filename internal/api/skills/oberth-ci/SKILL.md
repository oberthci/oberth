---
name: oberth-ci
description: Follow CI and repair holds; promote exact unassisted evidence.
metadata:
  version: {{server-version}}
---
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; release needs exact consent.
Reuse action consent.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs.
Argo runs CI; Tasks only observe.

For :push throughout these references, use Git and existing reads, get or append your live claim,
or list, exec, resume or patch your own holds; otherwise ask an operator.

Open [display](references/display.md) once before reporting the first run fact.
Open [fix](references/fix-resume.md) only before handling a held notice.
Open [patch](references/patch.md) before final hold resume and commit.
Open [retry](references/retry.md) only when the next line names run_resume or oberth.resume=1.
Open [hold details](references/hold-details.md) for stale passes, counts, deadlines,
arming/input refusals or missing receipts.
Open [recovery](references/observe.md) only for gaps, deadlines, cancellation, lost
replies, restarts/upgrades, host/protocol trouble, notices or event/issue reads.
Reuse evidence; no reference needs rereading.

With consent:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1`.
Without oberth.run/oberth.resume, push is parked and creates no run.
Held-step assistance is enabled for eligible branch runs by default; oberth.assist=0 opts out.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep it.
-o oberth.agent=lane or OBERTH_AGENT
Review/waiting/close/release/delete/merge ends it; reads never renew.
After pushing, resolve the receipt to its exact run ID.
If run_wait blocks, first: `run_wait {"id":"11111111","until":"held"}`.
Handle holds, resume, repeat until terminal.
Background Tasks: attach one finished observer before notices; only it reports the verdict:
`run_wait {"id":"11111111","until":"finished"}`.
Assist: attach holds to the finished observer:
`run_wait {"id":"11111111","until":"held","after_task":"<finished-task-id>"}`.
Initially all retained notices, even released; continue with previous after_task.
Notices grant no inspection access.
Hosts retain handles, honor bridge pollIntervalMs, stop at terminal state and deliver results once.
Decline, no answer, release and TTL never cancel observation.
Never use a global event-ID set or cursor loop for CI.

At terminal read `run_get {"id":"11111111"}` once; reuse it.
If cancelled, show who cancelled and stop without fixing code or rerunning.
Do not call commit_status or run_get after each wait or hold notice.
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
On refusal, ask an administrator to promote that SHA via the printed command or enable policy.
Never bypass it through a direct default-branch push.
Use a passed unassisted run for the exact commit. Observe receipt:
`promote_status {"id":"11111111"}` through its successor/publication outcome;
keep run observers independent. Confirm delivery with publication_list;
a passed test alone is not delivery. object_sha is accepted; commit_sha is tested.
