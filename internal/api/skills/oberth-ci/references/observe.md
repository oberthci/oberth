# Recovery

MCP and CLI disagree? Compare `oberth system status` with the MCP server identity.

On snapshot_needed read current run/hold state; history is incomplete. Partial pages are never
drained. At terminal drain notices until holds_drained or incomplete history.
At default 24h read state and reattach unfinished phases; explicit deadlines end only the requested
observation. Cancellation ends only its observer.
After restart reuse the handle with the same server/connection settings; otherwise rediscover
records and reattach. Lost reply: read durable state before repeating an action.

Resource reads do not activate this skill. Approval belongs to the originating server and
complete manifest. On changed manifest, unknown old URI, hash or size mismatch or frontmatter
mismatch, stop, rediscover and obtain approval. After upgrades reconnect and explicitly reload
the new skill or start a fresh conversation before CI. Cached skills can name valid
tools; valid calls cannot detect a stale workflow.
Zero discovery TTL keeps loaded prose in context.
Keep server origin on every reference.
Clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1,
start a new session, rediscover and attach; CI never restarts.
On protocol/header mismatch, end Task observation; show the update remedy once.
Without MCP Tasks (including "Observation Tasks are required."), use the verified joined CLI's
installed references/cli.md procedure.

Use events_wait only for explicit event/issue browsing. For issues select issue.updated; refresh
issue_list or issue_get. Continue next_after_id with unchanged filters; new filters start fresh
history. Its deadline ends waiting, never ID-page eligibility. Gaps need current-state reads
and incomplete-history reporting.
Batches: `issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`.
For issue titles, write a short_title of at most 60 characters when the title is longer.
Assign: `issue_update {"id":2,"milestone":1}`; zero clears, due empty clears. kind is create-only.
Issue work: issue_lock, issue_get, issue_update repo, branch and expected_revision, push, promote,
release, issue_close. Delivery is observed, never set; unknown: read again.
