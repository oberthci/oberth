# Connect an agent
An uplink is an authenticated agent identity, separate from the administrator; pipeline declarations
cannot widen its access. Use the [agent skill](../agent/skills/oberth/SKILL.md) for setup.
## Install, invite and join
Choose the Kubernetes context; follow [install review](install.md#review-and-install). Reuse
consent; show deploy key, next actions and private recovery copies. Administrators invite to one
repository with `oberth invite --repo <upstream/organization/name>` or a whole upstream with `invite
<upstream>`. Register repos with the [verified fingerprint](install.md). Join binds no clone:
`oberth join <invitation-file>`, `oberth repo list`, then `oberth repo add <forge-url>`. It selects
a visible registered repo, pins join's SSH host keys and prints `bound:
<upstream>/<organization>/<repository>`. `--upstream <name>` must match; `--known-hosts <file>`
replaces pins. Missing repos print the administrator's registration command:
`Repository is not available in this uplink's scope.`
`Ask an administrator to register it and check this uplink's scope.`
Show invitation scope, expiry and path, never contents. Unused invitations expire within seven days;
shorten with `--expires 1h`. Reinvite; join removes spent files. Elsewhere, clone or use `oberth
repo add <forge-url>`. Admin stays selected; choose the joined profile for tools and pushes:
`OBERTH_PROFILE=<uplink-profile> oberth repo list`
`OBERTH_PROFILE=<uplink-profile> oberth repo add <forge-url>`
`oberth whoami --profile <uplink-profile>` shows identity, scope, server and Git repo from private
`installation.json`, without live checks; older fields may be blank. `oberth commit status <ref>`
shows CI; `oberth renew` renews within its permitted period.
## Connect the tools
MCP connects tools over stdio. Register join's absolute command verbatim:
`<absolute-oberth-path> mcp --profile <uplink-profile>`. Admin profiles are refused.
Never substitute a bare name or checkout file. Profile HTTPS pins need no CA edits or key paths.
Use CLI until tools connect; missing profile selection gives setup guidance.
The server, enrollment and standalone CLI use MCP 2026-07-28; the bridge also accepts 2025-06-18.
Codex CLI 0.177.x needs no Tasks; waits block ≤600s; set `mcp_servers.oberth.tool_timeout_sec`=900.
For assistance, use `run_wait until=held`; after `timed_out:true`, read state before another wait.

| Host | Handshake | Waits | Channel |
| --- | --- | --- | --- |
| Claude Code (interactive) | Skill approval | Tasks | Optional preview |
| Codex | Resource read if no approval UI | Negotiated waits | Walk pending |
| Other MCP hosts | Approval or resource read | Negotiated waits | If supported |

Use available host approval; otherwise read and follow the resource. Recovery never restarts CI.
For negotiated waits, retain Task handles, honor pollIntervalMs and follow capability refusals.
Codex qualification is the coordinator's post-deploy walk.
[Agent plugins](install.md#agent-plugins): setup and run display; [CI facts](../agent/channel.md).
Choose issue priority: high = P1 (broken,
insecure, data at risk); medium = P2 and what the owner asks now; low = minor findings. File low
findings; never drop them. Default: medium. Use `--priority` on issue create, update and list; list
accepts a comma-separated set. REST: POST `/api/issues`, POST `/api/issues/update` (ID in body), GET
`/api/issues?priority=high`.
## Run many agents
Give each agent its own scoped identity and private key/profile; never share credentials. Invite and
join once per agent, or use `oberth uplink add --identity agent --scope '["<upstream/org/repo>"]'
--bearer-file <private-file>`. Bearer issuance is a local identity write; invitations also support
SSH. Size with install/upgrade `--source-concurrent-runs N` (1..100, default 4) or chart
`sourceDelivery.concurrentRuns`; source delivery/storage scale too; admission stays independent.
Each identity may hold 64 HTTP event waits, 64 native log streams and 64 active MCP Tasks, with four
waits and four streams outside shared pools of max(256,64+N) each.
`observations.retainedPerIdentity` sets Tasks per identity (1..65536, default 1024); owned event
watches with a session reference use that cap per session, other Tasks per identity. At limit times
N, the largest holder's oldest finished Task goes after its first hour. Refusals show usage and time
until a slot opens. Polling, mutations and CLI waits retain no Tasks. A quota follow notice
preserves promotion success; follow its command later. Discovery keeps no session; close
waits/streams and cancel unused Tasks; headers keep identity shares.
## Push, observe and respond
Review the commit and obtain consent, then request CI with `git push oberth HEAD:refs/heads/change
-o oberth.run=1`. Without oberth.run or oberth.resume, pushes are parked (no run). Use the table's
handshake for the versioned skill and references. On upgrade, reconnect and reload or read fresh
resources, or start a fresh conversation. Verify origin, complete manifest, hashes and sizes before
CI. Without MCP Tasks, background `oberth run wait <run>`; `oberth log <run>` shows logs. For
assistance, use `oberth run wait <run> --until held`; read state after a timeout.
## Evidence, promotion and release
Paste canonical bridge display blocks verbatim; without tools, paste public CLI run output whole.
Keep reasons complete, native detail separate, accepted objects distinct from tested commits. Use a
passed unassisted run for the exact commit. An assisted run is never promotion evidence. See
[promotion](releasing.md#agent-promotion) and [release](releasing.md#release-your-project).
Milestones group work; labels are per occasion. Resolve lost mutation replies from durable state.
## Fix a held step or retry a terminal failure
Use [operations](operations.md#wait-retry-and-assist) and versioned [fix/resume
guidance](../internal/api/skills/oberth-ci/references/fix-resume.md). Eligible branch runs enable
held-step assistance by default under the secret-route guards.
## Tool authority by identity
Call MCP `tools/list` for the connected identity’s current tools, generated from the registry.
Listed tools still require live credentials, repository scope, ownership and service policy.
A :push identity stays restricted even with admin set. Metrics-only and unauthenticated callers
cannot use tools. SSH keys, bearer and certificates do not widen these authority classes.

For :push, each repair action has the following answer under the service's current guards:

| Repair action | :push | Reason |
| --- | --- | --- |
| Wait until held | yes | Own visible run; terminal also returns. |
| Hold list | yes | Passive read of own run's live holds. |
| Claim | yes | Opens own hold; attribution grants nothing. |
| Exec | yes | Own eligible hold; no secret step may follow. |
| Resume | yes | Own eligible hold; no secret step may follow. |
| Release | yes | Own branch run; release without rerun. |
| Cancel own run | yes | Own branch run; audit reason required. |
| Own events | yes | Own visible events only. |
| Renew | yes | Own live key; identity, scope and lifetime stay bounded. |
| Read issue of branch | no | Requires own live claim; branch name is insufficient. |

A coordinator-owned claim still refuses the lane's issue read. `TestPushIdentityRepairLifecycle`
pins both parallel failures, the following secret step, exact notices and refusals; its control
completes both repairs. `TestPushBranchIssueReadNeedsOwnClaim` pins coordinator/own-claim reads.
