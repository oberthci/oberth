---
name: oberth
description: Connect to Oberth CI.
---
Approve the source server's full oberth-ci manifest.
Load the skill once per session and again when the server version changes.
[Setup](references/setup.md) only to fetch, install, join or repair. Reuse connections.
[CLI](references/cli.md) only when MCP is unavailable, skills fail, "Observation Tasks are
required." or protocol errors.
Use your agent label. Count live identity+agent (default: identity). Locks show covering runs.
Park fix/<id>-slug at base. Confirm claim and issue_get before edits.
issue_append results/next step after checks/fixes and before handoff.
After push: run_wait receipt run ID; no Tasks or channel: background CLI wait.
With a channel, start no wait. Read logs, fix own holds with consent.
