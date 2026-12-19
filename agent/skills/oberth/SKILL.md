---
name: oberth
description: Connect to Oberth CI.
---
server/discover, skills/list: approve the originating server's complete oberth-ci manifest; load its
versioned SKILL.md once; do not reload.
[Setup](references/setup.md) only to fetch, install, join or repair setup; reuse connections.
[CLI](references/cli.md) only when MCP is unavailable, skills cannot load, or "Observation Tasks are
required." / protocol errors.
Owner writes/pushes renew 1h; live runs keep claims. Helpers: own agent on issue calls.
Park fix/<id>-slug at base; confirm its claim, then issue_get before editing.
issue_append result/next step after checks/fixes and before handoff; reread the issue on doubt.
After CI push: run_wait receipt's run; read logs; fix own holds via oberth-ci with existing consent.
