---
name: oberth
description: Connect to Oberth CI.
---
server/discover, skills/list: approve the source server's full oberth-ci manifest.
Load its versioned SKILL.md once (do not reload).
[Setup](references/setup.md) only to fetch, install, join or repair. Reuse connections.
[CLI](references/cli.md) only when MCP is unavailable, skills fail, "Observation Tasks are
required." or protocol errors.
Owner writes/pushes renew 1h. Live runs keep claims. Use your agent label.
Count live identity+agent (default: identity). Locks show only covering runs.
Park fix/<id>-slug at base. Confirm claim and issue_get before edits.
issue_append results/next step after checks/fixes and before handoff. Reread on doubt.
After push: run_wait receipt run ID, read logs, fix own holds with consent.
