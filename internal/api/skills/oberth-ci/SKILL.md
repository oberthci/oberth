---
name: oberth-ci
description: CI and holds.
metadata:
  version: {{server-version}}
---
An assisted push is consent for exec and resume in that run.
Ask again before commit, push or promote; release needs exact consent.
Reuse that action's consent.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs.
For :push, use Git and existing reads; get or append your live claim.
Read your own events. List, exec, resume, patch or release your own holds; cancel your own runs;
otherwise ask an operator.
Read:
[display](references/display.md) once before reporting the first run fact.
[fix](references/fix-resume.md) only before handling a held notice.
[patch](references/patch.md) before final resume/commit.
[retry](references/retry.md) only when the next line names run_resume or oberth.resume=1.
[holds](references/hold-details.md) for stale passes, counts, deadlines,
arming/input refusals, lost receipts.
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
Channel: no events_wait; cursor survives outages.
Otherwise Background Tasks: keep exactly one standing watch per session:
`events_wait {"own":true,"timeout_s":86400}`. Kinds:
run.held, run.hold_ended, run.finished, promotion.finished, publication.failed, release.published.
Start the next watch only from returned next_after_id; keep filters.
Tasks: never loop on a timeout; report it and read state.
Hosts report task-wait progress within 4 minutes.
Hosts retain handles, honor bridge pollIntervalMs, stop at terminal state and deliver results once.
finished observer: after_task uses the server's 26-character task ID, not host background ID.
Coverage includes all retained notices, even released holds; notices grant no inspection access.
Decline, no answer, release and TTL never cancel finished observation.
At terminal read `run_get {"id":"11111111"}` once; reuse it.
If cancelled, show who cancelled and stop without fixing code or rerunning.
No commit_status/run_get per notice.
Follow the server's next line; advice never starts a retry.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Otherwise read failure.retry_hint.action:
rerun: run_rerun once per code change, after consent.
Rerun recurs: show reason; then stop and tell the person.
none: read run_logs for failed_step and retry_hint.detail:
if the logs show a code fault, fix locally, obtain
commit/push consent and follow terminal retry. Otherwise show the reason, detail and log lines
to the person and stop.
wait (with after), retry_publication, or an unknown hint: show reason/hint; stop;
do not take an automatic action.
With exact-SHA/destination consent:
`promote {"repo":"origin/team/widget","sha":"1111111111111111111111111111111111111111"}`.
Uplinks need uplinks_may_promote: true in default-branch .oberth/promotion.yaml.
Refused: administrator must promote or enable policy.
Never bypass it through a direct default-branch push.
Use a passed unassisted run for the exact commit. Observe promote_status;
keep run observers independent. Check publication_list delivery;
a passed test alone is not delivery. object_sha accepted; commit_sha tested.

## Fix-resume
Open in time; diagnose, patch, test there, then resume.
Files from earlier steps can be fixed here.
Unrelated flake: resume once unpatched; report its issue.
Release superseded holds; they retain Pods and CPU.
Native deadline too soon: raise it next run; assist TTL cannot extend it.
Commit fixes; get a clean run for the final SHA.
