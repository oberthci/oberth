# Recovery
MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.
On snapshot_needed read run/hold state. Partial pages are never drained.
At terminal drain until holds_drained or incomplete history. At the 24h default,
read state and reattach. Expiry/cancel ends only that watch.
Restart? Reuse handle or reattach.
Lost reply? read durable state before repeating an action.

Approve the originating server's complete manifest with host skill approval;
otherwise read its resources. On hash or size mismatch or bad frontmatter stop and recheck.
Load the skill once per session and again when the server version changes;
valid calls cannot detect stale prose. Zero discovery TTL retains prose;
keep server origin on references. Protocol/header mismatch: end Task observation;
show the update remedy once. Only on "Observation Tasks are required.", use
verified joined CLI references/cli.md.
Blocking waits: default 240 s, max 600 s. On timeout, follow the tool answer.
run_wait: pass back after_holds and hold_end_cursor. Tasks pass after_task instead.
Held Tasks also accept hold_end_cursor from run_hold_list.
issue.assigned on assign/note.
run_rerun review_only=true isn't evidence.
Push fix/<id>-slug claims editable issues, sets blank repos in scope.
Writes/fix pushes renew 1h. Live runs keep it. Close/release/delete/merge ends it.
events_wait issue.updated? refresh issue_list or issue_get.
Keep filters and next_after_id on timeout. Gaps? Reread, report gaps.
Creator/admin sets verify_live. Pins link. No delete/unset on open.
issue_list awaiting_verification. issue_append text and verification confirm/reject.
Branch pushers only reject. Unknown bars confirm. Unscoped admin issue_close needs reason.
`issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`.
short_title max 60.
`issue_update {"id":2,"milestones":[1]}`; [] clears, due empty clears. kind is create-only. Issue
work: issue_lock, issue_get, issue_update repo branch expected_revision, push, promote,
release, issue_close.

No self-review, even parked.
review_record repo sha run_id verdict (ok/changes) text [issue_id].
