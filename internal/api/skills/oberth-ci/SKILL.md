---
name: oberth-ci
description: Follow Oberth CI, inspect failures and live holds, resume serial fixes, and promote exact unassisted evidence.
metadata:
  version: {{server-version}}
---

Reuse consent already given for the same concrete action. Obtain missing consent before a commit, push, rerun, promotion or release.
Argo executes CI; observations never submit work. Load both [fix/resume](references/fix-resume.md) and [display](references/display.md) before following a run.
This installed-version skill owns independent observation phases. Argo owns execution.

An agent push requests CI with -o oberth.run=1; otherwise it is parked and creates no run.
After pushing, resolve the receipt to its exact run ID. Parked pushes have no run.
Before handling notices, attach one run_wait with until finished. Keep that Task independent of every prompt and hold observer.
For assistance-enabled runs attach until held with after_task naming the finished observer, preserving its saved live holds.
Initial hold coverage includes all retained notices, even released holds before attachment. A notice grants no inspection permission.
Poll tasks/get on each handle, honoring pollIntervalMs: two seconds initially, ten after one minute. Hosts retain handles and deliver each result once.
Reattach unfinished hold coverage using after_task before handling notices. Only the finished observer announces the verdict.
On snapshot_needed read current run and hold state; do not claim complete history. Partial pages are never drained.
At terminal drain notice pages until holds_drained or incomplete history. Decline, no answer, release and TTL never cancel finished observation.
At the default 24-hour deadline read state and reattach unfinished phases; explicit deadlines end the requested observation.
After restart use the saved handle with the same server name and connection settings. Otherwise rediscover durable records and attach afresh.
Cancellation ends only that observer. Tasks never start, resume, retry, promote or cancel CI.
For a completed finished observation, read run_get; if cancelled, show who cancelled and stop without fixing code or rerunning. Otherwise, when resumed_from is absent, read failure.retry_hint.action. rerun: run_rerun once per code change; if that rerun also asks for rerun, show the reason, then stop and tell the person.
none: read run_logs for failed_step and retry_hint.detail; if the logs show a code fault, fix the code, obtain commit/push consent and push again; otherwise show the reason, detail and log lines to the person and stop.
wait (with after), retry_publication, or an unknown hint: show the reason and hint to the person, then stop; do not take an automatic action.
For each held notice read run_hold_list for current availability; ended holds are historical. After consent inspect with run_hold_exec, push the fix, then release with run_hold_abandon. Never replay an exec after an uncertain reply.
Observe each exact promotion receipt with promote_status through its existing successor and publication outcome; keep run observers independent.
For explicit issue browsing, select issue.updated and refresh issue_list or issue_get.
Use events_wait only for explicit event or issue browsing. Continue next_after_id with the same filters; changed filters start fresh history selection.
Its deadline ends waiting, never ID-page eligibility. A gap requires current-state reads and honest incomplete-history reporting.
object_sha is the accepted object; commit_sha is the tested commit. Confirm delivery with publication_list.

After consent, push the reviewed commit with `git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1`.
Attach finished coverage with `run_wait {"id":"11111111","until":"finished"}` using the receipt's exact ID.
Attach initial holds with `run_wait {"id":"11111111","until":"held","after_task":"<finished-task-id>"}`; replace the placeholder with the finished handle.
Continue holds by passing the previous handle in after_task; never keep a global event-ID set or cursor loop for CI.
For a finished observation, use `run_get {"id":"11111111"}` with the exact run ID.
Failure inspection uses `run_logs {"id":"11111111","step":"test"}` with the reported failed step.
A rerun hint permits `run_rerun {"id":"11111111"}` once per code change; never repeat it without a new explicit decision.
For live holds, use `run_hold_list {"id":"11111111"}` before offering inspection.
Review the named step's currently selected hold, argv and timeout. Consent does not bind a previously displayed Pod UID.
If consent names only a previously displayed Pod, do not dispatch against a replacement; obtain a current-step decision first.
An explicit inspected action can use `run_hold_exec {"id":"11111111","step":"test","argv":["pwd"],"timeout_s":60}`.
Commands use the step's identity and mounts and may change files or downstream outputs. Never print its environment or credential files.
After inspection and an authored fix, release with `run_hold_abandon {"id":"11111111","step":"test"}`.
Assistance and same-Pod resume remain disabled until separately enabled under the existing revision-4 assist and secret-route gates.
For an enabled same-Pod resume, follow the returned mode and keep the current hold live until the authorized handoff; see fix/resume.
After a resumed pass, reuse authorization already given for that exact fresh full run and invoke run_rerun directly.
Only when the fresh-run decision is unresolved, use `run_next {"id":"11111111"}`. Accept returns the exact R2/F decision; it submits nothing.
The host must explicitly invoke run_rerun once after an accepted decision. Decline, cancellation and no answer submit nothing.
An elicitation answer grants no scope, role, grant, native identity or unassisted evidence. Never send a bespoke approval flag.
For promotion, after exact-SHA/destination consent use `promote {"repo":"origin/team/widget","sha":"1111111111111111111111111111111111111111"}`, then observe its receipt and publication.
Observe its exact receipt with `promote_status {"id":"11111111"}`; a passed test alone is not delivery.
After a lost mutation reply or restart, read durable state before repeating an action; never replay uncertain inspection exec.
Resource reads alone do not activate this skill. Approval belongs to the originating server and this complete manifest.
For a changed manifest, unknown old URI, hash or size mismatch, stop using it and rediscover and obtain approval.
Reconnect and explicitly reload the new skill, or start a fresh conversation, before continuing CI after an upgrade.
A cached S1 event-loop skill can still name valid tools after S2 ships; valid calls cannot detect its stale workflow.
Clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1, start a new session, then rediscover and attach; CI never restarts.
Zero discovery TTL does not remove already-loaded prose from context. Keep the server origin attached to every reference.
