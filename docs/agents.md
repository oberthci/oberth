# Connect an agent
An uplink is an authenticated agent identity, separate from the administrator; pipeline declarations
cannot widen its access. Use the [agent skill](../agent/skills/oberth/SKILL.md) for setup.
## Install, invite and join
The person chooses the Kubernetes context. Follow [install review](install.md#review-and-install).
Reuse consent for that concrete change; show deploy key, next actions and private recovery copies.
Administrators: `invite --repo` is for one repository, `invite <upstream>` for every one there:
```sh
oberth invite --repo <upstream/organization/name>
```
The administrator registers repositories using the [verified forge fingerprint](install.md).
Join binds no fresh clone; list visible repositories and bind the checkout:
```sh
oberth join <invitation-file>
oberth repo list
oberth repo add <forge-url>
```
For a joined profile, `oberth repo add <forge-url>` selects a visible registered repository by forge
URL and pins SSH host keys saved by join. It prints `bound: <upstream>/<organization>/<repository>`.
`--upstream <name>` must match; `--known-hosts <file>` replaces pins. Unavailable repositories say
`Repository is not available in this uplink's scope.` and print the administrator's registration
command. Remedy: `Ask an administrator to register it and check this uplink's scope.`
Show an invitation's scope, expiry and path, never its contents. Unused invitations last seven days
at most; shorten with `--expires 1h`. Invite again for a new file; join removes spent files.
For another installation, use a fresh clone or explicitly rebind with `oberth repo add <forge-url>`.
An administrator profile stays selected; select the joined profile explicitly:
```sh
OBERTH_PROFILE=<uplink-profile> oberth repo list
OBERTH_PROFILE=<uplink-profile> oberth repo add <forge-url>
```
Select that uplink profile for the agent connection and pushes; never use admin credentials.
`oberth whoami --profile <uplink-profile>` shows saved identity, scope, server and Git repository.
Only owner-private `installation.json` is read; older fields may be blank, with no live checks.
`oberth commit status <ref>` shows CI; `oberth renew` renews within its permitted renewal period.
## Connect the tools
MCP connects agent tools over stdio. Register the absolute command printed by join:
`<absolute-oberth-path> mcp --profile <uplink-profile>`. Use that uplink profile verbatim.
Never substitute a bare name or checkout file; admin profiles are refused.
The profile pins HTTPS trust; no private-CA edits or key paths are needed.
Use CLI commands until tools connect; missing profile selection gives setup guidance.
The server, enrollment and standalone CLI use MCP 2026-07-28; the bridge also accepts 2025-06-18.
Codex CLI 0.177.x needs no Tasks support; waits block for at most 600 seconds.
For assistance, use `run_wait until=held`; after `timed_out:true`, read state before another wait.
Native Tasks and forms need Claude Code 2.1.331+ in the interactive terminal main conversation,
v2 runtime, direct Anthropic connection, feature flags and MCP skills enabled; Fable, Opus 4.8,
Sonnet 5, Haiku 5.5 or later. Pro/Max/Ultra qualify; Team/Enterprise need organization enablement.
One-shot, SDK and cloud sessions are outside this floor. Other hosts need equivalent skill loading,
Tasks and form interaction for that path. Tasks support alone (2.1.304) is insufficient.
Clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1,
then start a new session and rediscover/attach. Keep the same server name, transport, command/URL,
args, env, headers and timeout for same-session recovery. Otherwise read durable state and attach
afresh. Recovery never restarts CI. Unsupported hosts must upgrade or use the standalone CLI.
[Agent plugins](install.md#agent-plugins): setup and run display; [CI facts](../agent/channel.md);
setting `mcp_servers.oberth.tool_timeout_sec` = 900.
Choose issue priority: high = P1 (broken, insecure, data at risk); medium = P2 and what the owner
asks now; low = minor findings. File low findings; never drop them. Default: medium.
Use `--priority` on issue create, update and list; list accepts a comma-separated set.
REST: POST `/api/issues`, POST `/api/issues/update` (ID in body), GET `/api/issues?priority=high`.
## Run many agents
Give each agent its own scoped uplink identity and private key/profile; never share credentials.
Use `oberth invite --repo <upstream/organization/name>` and join once per agent, or provision with
`oberth uplink add --identity agent --scope '["<upstream/org/repo>"]' --bearer-file <private-file>`.
Bearer issuance is a local identity write; invitations also support separate SSH keys/profiles.
Size for agents: install/upgrade `--source-concurrent-runs N` (1..100, default 4) or chart
`sourceDelivery.concurrentRuns`; source delivery/storage scale too; admission stays independent.
Each identity may hold 64 HTTP event waits, 64 native log streams and 64 active MCP Tasks.
Each identity gets four waits and four streams outside shared pools of max(256,64+N) each.
Retention: `observations.retainedPerIdentity` sets Tasks per identity (1..65536, default 1024).
Owned event watches with a session reference use that cap per session; other Tasks share the
identity cap. At limit times N, the largest holder's oldest finished Task goes after its first hour.
Refusals show usage and time until a slot opens; polling, mutations and CLI waits retain no Tasks.
A quota follow notice preserves promotion success; use its command to follow CI later.
Discovery keeps no session; close waits/streams, cancel unused Tasks; headers keep identity shares.
## Push, observe and respond
After reviewing the commit and obtaining consent, request CI with
`git push oberth HEAD:refs/heads/change -o oberth.run=1`. Without oberth.run or oberth.resume,
a push is parked (no run). Approve and load the versioned oberth-ci server skill and its references.
Resource reads do not activate skills. Upgrade: reconnect and reload, or start a fresh conversation.
Verify its origin, complete manifest, hashes and sizes before continuing CI.
Without MCP Tasks, run `oberth run wait <run>` in the background; `oberth log <run>` shows logs.
For assistance, also use `oberth run wait <run> --until held`; read state after a timeout.
## Evidence, promotion and release
Paste canonical bridge display blocks verbatim; without tools, paste public CLI run output whole.
Keep reasons complete, native detail separate, and accepted objects distinct from tested commits.
Use a passed unassisted run for the exact commit. An assisted run is never promotion evidence.
See [promotion](releasing.md#agent-promotion) and [release](releasing.md#release-your-project).
Milestones group work; labels are per occasion. Resolve lost mutation replies from durable state.
## Fix a held step or retry a terminal failure
Use the [operations procedure](operations.md#wait-retry-and-assist) and versioned
[fix/resume guidance](../internal/api/skills/oberth-ci/references/fix-resume.md) for these distinct
flows. Eligible branch runs enable held-step assistance by default under the secret-route guards.
