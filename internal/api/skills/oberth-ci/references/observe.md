# Observation recovery and explicit browsing

MCP and CLI disagree? Compare `oberth status` with the MCP server identity.

On snapshot_needed read current run and hold state; do not claim complete history. Partial pages
are never drained. At terminal drain notice pages until holds_drained or incomplete history.
At the default 24-hour deadline read state and reattach unfinished phases; explicit deadlines end
only the requested observation. Cancellation ends only that observer.
After restart use the saved handle with the same server name and connection settings. Otherwise
rediscover records and reattach. After lost mutation replies, read durable state before repeating.

Resource reads alone do not activate this skill. Approval belongs to the originating server and
this complete manifest. For a changed manifest, unknown old URI, hash or size mismatch, stop,
rediscover and obtain approval. The same applies to a frontmatter mismatch. Reconnect and
reload the new skill or start a fresh conversation before CI after an upgrade. A cached event-loop
skill can still name
valid tools; valid calls cannot detect its stale workflow.
Zero discovery TTL does not remove already-loaded prose from context.
Keep the server origin attached to every reference.
Clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1,
start a new session, then rediscover and attach; CI never restarts.
On a protocol or header mismatch, end Task observation and show the update remedy once.
Without MCP Tasks, including "Observation Tasks are required.", use the installed skill's
references/cli.md procedure with the verified joined CLI.

Use events_wait only for explicit event or issue browsing. For issues select issue.updated and
refresh issue_list or issue_get. Continue next_after_id with unchanged filters; otherwise start
fresh. Its deadline ends waiting, never ID-page eligibility. A gap requires
current-state reads and honest incomplete-history reporting.
Issue work: issue_lock, issue_get, issue_update repo, branch and expected_revision, push, promote,
release, issue_close. Delivery is observed, never set; unknown: read again.
