# Recovery
MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.
On snapshot_needed read run/hold state; history partial. Partial pages are never drained.
At terminal drain until holds_drained or incomplete history. At the 24h default,
read state and reattach. Deadlines and cancellation end only their observation.
After restart reuse server/connection handle, or rediscover/reattach.
Lost reply: read durable state before repeating an action.

Approve the originating server's complete manifest with host skill approval;
otherwise read its resources. On hash or size mismatch or frontmatter mismatch: stop,
rediscover and verify.
Load the skill once per session and again when the server version changes;
valid calls cannot detect stale prose. Zero discovery TTL retains prose;
keep server origin on references. Protocol/header mismatch: end Task observation;
show the update remedy once. Only on "Observation Tasks are required.", use
verified joined CLI references/cli.md.
Blocking waits: default 240 s, max 600 s. On timeout, follow the tool answer.
run_wait: pass back after_holds and hold_end_cursor. Tasks pass after_task instead.
Held Tasks also accept hold_end_cursor from run_hold_list.
Push fix/<id>-slug claims editable open issues and fills blank manual repos in scope.
Writes/fix pushes renew 1h. Live runs keep it. Close/release/delete/merge ends it.
On events_wait issue.updated refresh issue_list or issue_get.
Keep filters and next_after_id across timeouts. On gaps read state and report incomplete history.
Set verify_live to defer closure. issue_list awaiting_verification. Use issue_append with
text and verification confirm/reject. Pusher only rejects.
Batches:
`issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`.
Long titles: short_title, max 60 chars.
Assign:
`issue_update {"id":2,"milestones":[1]}`; [] clears, due empty clears. kind is create-only. Issue
work: issue_lock, issue_get, issue_update repo, branch and expected_revision, push, promote,
release, issue_close.
