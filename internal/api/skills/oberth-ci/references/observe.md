# Recovery
MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.
On snapshot_needed read run/hold state; history is partial. Partial pages are never drained. At
terminal drain notices until holds_drained or incomplete history. At default 24h read state and
reattach unfinished phases. Deadlines and cancellation end only their observation.
After restart reuse the server/connection handle, or rediscover/reattach.
Lost reply: read durable state before repeating an action.
Reads do not activate skills. Approve the originating server's complete manifest. On
changed manifest, unknown URI, hash or size mismatch or frontmatter mismatch: stop, rediscover,
obtain approval. After upgrades reconnect and explicitly reload the skill or start a new
conversation before CI; valid calls cannot detect stale prose.
Zero discovery TTL keeps prose; keep server origin on references. Clear
CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1, start a new
session, rediscover and attach; CI never restarts. Protocol/header mismatch: end Task observation;
show the update remedy once. Only on "Observation Tasks are required.", use
verified joined CLI references/cli.md.
Blocking waits: default 240 s, max 600 s; timed_out: call again.
run_wait: pass returned after_holds and hold_end_cursor back.
Browse: select issue.updated with events_wait; refresh issue_list or issue_get.
Continue next_after_id; keep filters or start new history. Deadlines end waiting, not ID-page
eligibility. Gaps need state and incomplete-history reporting.
Priority: high = P1 (broken, insecure, data at risk); medium = P2 and
what the owner asks now; low = minor findings. File low findings; never drop them.
Batches:
`issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`.
Long titles: short_title, max 60 characters.
Assign:
`issue_update {"id":2,"milestone":1}`; zero clears, due empty clears. kind is create-only. Issue
work: issue_lock, issue_get, issue_update repo, branch and expected_revision, push, promote,
release, issue_close. Delivery is observed; unknown: read again.
