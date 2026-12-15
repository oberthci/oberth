---
name: oberth-ci
description: CI, hold repair, exact unassisted promotion.
metadata:
  version: {{server-version}}
---
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; release needs exact consent.
Reuse that action's consent.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs.
For :push throughout these references, use Git and existing reads, get or append your live claim,
or list, exec, resume or patch your own holds; otherwise ask an operator.
Read:
[display](references/display.md) once before reporting the first run fact.
[fix](references/fix-resume.md) only before handling a held notice.
[patch](references/patch.md) before final hold resume and commit.
[retry](references/retry.md) only when the next line names run_resume or oberth.resume=1.
[hold details](references/hold-details.md) for stale passes, counts, deadlines,
arming/input refusals or missing receipts.
[recovery](references/observe.md) only for gaps, deadlines, cancellation, lost
replies, restarts/upgrades, host/protocol trouble, notices or event/issue reads and priority.

Reuse evidence; no reference needs rereading.
With consent:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1`.
No oberth.run/oberth.resume: parked and creates no run.
Held-step assistance is enabled for eligible branch runs by default; oberth.assist=0 opts out.
Push fix/<id>-slug claims; holder writes/pushes renew 1h; live runs keep it.
-o oberth.agent=lane or OBERTH_AGENT
Review/waiting/close/release/delete/merge ends it; reads never renew.
After pushing, resolve the receipt to its exact run ID.
If run_wait blocks: `run_wait {"id":"11111111","until":"held"}`.
Handle holds, resume, then wait with until=held again until terminal.
If you leave a hold, wait with until=finished.
Background Tasks: keep exactly one standing watch per session:
`events_wait {"own":true,"timeout_s":86400}`. Select kinds:
run.held, run.hold_ended, run.finished, promotion.finished, publication.failed, release.published.
Start the next watch only from returned next_after_id; keep filters.
Never loop on a timeout; report it and read state.
Hosts report task-wait progress within 4 minutes.
Hosts retain handles, honor bridge pollIntervalMs, stop at terminal state and deliver results once.
finished observer: after_task uses the
server's 26-character task ID, not host background ID.
Coverage includes all retained notices, even released holds; notices grant no inspection access.
Decline, no answer, release and TTL never cancel finished observation.
At terminal read `run_get {"id":"11111111"}` once; reuse it.
If cancelled, show who cancelled and stop without fixing code or rerunning.
No commit_status/run_get after each wait/hold notice.
Follow the server's next line; advice never starts a retry.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Otherwise read failure.retry_hint.action:
rerun: run_rerun once per code change, after consent: `run_rerun {"id":"11111111"}`.
Rerun recurs: show reason, then stop and tell the person.
none: read run_logs for failed_step and retry_hint.detail:
`run_logs {"id":"11111111","step":"test"}`; if the logs show a code fault, fix locally, obtain
commit/push consent and follow terminal retry. Otherwise show the reason, detail and log lines
to the person and stop.
wait (with after), retry_publication, or an unknown hint: show reason/hint; stop;
do not take an automatic action.
With exact-SHA/destination consent:
`promote {"repo":"origin/team/widget","sha":"1111111111111111111111111111111111111111"}`.
Uplinks need uplinks_may_promote: true in default-branch .oberth/promotion.yaml.
Refused: ask an administrator to promote this SHA or enable policy.
Never bypass it through a direct default-branch push.
Use a passed unassisted run for the exact commit. Observe:
`promote_status {"id":"11111111"}` through successor/publication outcome;
keep run observers independent. Check publication_list delivery;
a passed test alone is not delivery. object_sha accepted; commit_sha tested.
