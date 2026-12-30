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
Schedules take a CI `file`. Elsewhere `oberth-schedule` is empty.
Push fix/<id>-slug to claim editable open issues. Upstream access lets the push fill a
manual issue's blank repo there. Writes/fix pushes renew 1h. Live runs keep it.
Reads never renew. Close/release/delete/merge ends it.
On issue.updated (events_wait), refresh issue_list or issue_get.
Keep next_after_id filters. Deadlines preserve ID pages. Check state and report gaps.
`issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`.
For long titles use short_title ≤60.
`issue_update {"id":2,"milestones":[1]}`; [] clears, due empty clears. kind is create-only. Issue
work: issue_lock, issue_get, issue_update repo, branch and expected_revision, push, promote,
release, issue_close.
