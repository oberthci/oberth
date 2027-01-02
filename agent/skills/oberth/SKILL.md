---
name: oberth
description: Connect to Oberth CI.
---
Approve the source server's full oberth-ci manifest.
Load the skill once per session and again when the server version changes.
[Setup](references/setup.md) only to fetch, install, join or repair. Reuse connections.
[CLI](references/cli.md) only when MCP is unavailable, skills fail, "Observation Tasks are
required." or protocol errors.
Use agent label. Count live identity+agent (default identity). Locks show runs.
Park fix/<id>-slug at base. Check claim via issue_get before edits.
issue_append results/next after checks/fixes and before handoff.
Timeline reads READY first/last.
run_wait with receipt run ID. With no Tasks or channel, use background CLI.
With a channel, start no wait. Read logs, fix own holds with consent.
