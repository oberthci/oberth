# Recovery
Missing templateRef? Check its name. Admins install WorkflowTemplate.
MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.
On snapshot_needed read run/hold state. Partial pages are never drained.
Drain terminal holds until holds_drained or incomplete history.
Expiry (default 24h) or cancel ends only the watch. Read state and reattach.
Restart? Reuse handle or reattach.
Lost reply? read durable state before repeating an action.

Use host approval for the originating server's complete manifest,
otherwise read its resources. Stop on hash or size mismatch or bad frontmatter.
Load the skill once per session and again when the server version changes;
valid calls cannot detect stale prose. Zero discovery TTL retains it.
Keep reference origins. Protocol/header mismatch? End Task observation.
Show update remedy once. Only on "Observation Tasks are required.", use
verified joined CLI references/cli.md.
Blocking waits: default 240 s, max 600 s. On timeout, follow the tool answer.
run_wait takes after_holds, hold_end_cursor. Tasks pass after_task instead.
Held Tasks also accept hold_end_cursor from run_hold_list.
issue.assigned on assign/note.
run_rerun review_only=true isn't evidence.
Push fix/<id>-slug claims editable issues, fills scoped blank repos.
Writes/fix pushes renew 1h. Live runs keep it. Close/release/delete/merge ends it.
events_wait issue.updated? refresh issue_list or issue_get.
Timeout? Keep filters and next_after_id. Reread/report gaps.
Creator/admin sets verify_live permanently. Pin fresh link. No open delete.
issue_list awaiting_verification. issue_append text and verification confirm/reject.
Branch pusher or unknown? Reject only. Unscoped admin issue_close needs reason.
`issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`.
short_title max 60.
`issue_update {"id":2,"milestones":[1]}`; [] clears, due empty clears. kind is create-only.
issue_lock, issue_get, issue_update repo branch expected_revision, push, promote,
release, issue_close.

No self-review, even parked.
review_record repo sha run_id verdict (ok/changes) text [issue_id].
