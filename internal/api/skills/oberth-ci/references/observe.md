# Recovery
Missing templateRef? Check name. Admins install WorkflowTemplate.
MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.
snapshot_needed? Read run/holds. Partial pages are never drained.
Drain to holds_drained or history gap.
Cancel/expiry ends watch only (24h default). Reread, reattach.
Restart? Reuse or reattach.
Lost reply? read durable state before repeating an action.
Push failed? Check refs/runs. Share receive ID.
Use host approval for the originating server's complete manifest,
otherwise read its resources. Stop on hash or size mismatch or bad frontmatter.
Load the skill once per session and again when the server version changes;
valid calls cannot detect stale prose. Zero discovery TTL retains it.
Keep origins. Protocol/header mismatch? End Task watch.
Show update remedy once. Only on "Observation Tasks are required.", use
verified joined CLI references/cli.md.
Blocking waits: default 240 s, max 600 s. On timeout, follow the tool answer.
run_wait: after_holds, hold_end_cursor. Tasks pass after_task instead.
Held Tasks also accept hold_end_cursor from run_hold_list.
issue.assigned on assign/note.
Non-pushers can run_rerun clean passed branches. review_only=true isn't evidence.
Schedules take CI `file`. Else oberth-schedule is empty.
Push fix/<id>-slug claims editable issues, fills scoped blank repos.
Writes/fix pushes renew 1h. Live runs keep it. Close/release/delete/merge ends it.
events_wait issue.updated? refresh issue_list or issue_get.
Keep next_after_id/filters. Reread/report gaps.
Creator/admin sets permanent verify_live. Pin a fresh resolved head. No open delete.
issue_list awaiting_verification. issue_append text + verification confirm/reject.
Branch pusher or unknown? Reject only. Unscoped admin issue_close needs reason.
`issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`.
short_title max 60. Owner lanes via `issue_timeline {"id":2}`.
`issue_update {"id":2,"milestones":[1]}`; [] clears, due empty clears. kind is create-only.
issue_lock, issue_get, issue_update repo branch expected_revision, push, promote,
release, issue_close.
