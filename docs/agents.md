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
The server, enrollment, CLI and tools bridge speak MCP 2026-07-28. The bridge negotiates any
initialize version with its server protocol. Blocking waits last at most 600 seconds.
Codex users set `mcp_servers.oberth.tool_timeout_sec = 900`.
For pushes, use the [narrow sandbox permissions and command](../agent/README.md).
For assistance, use `run_wait until=held`; on timeout, follow the tool answer.

| Host | Handshake | Waits | Channel |
| --- | --- | --- | --- |
| Claude Code (interactive) | Skill approval | Tasks | Optional preview |
| Codex | Resource read if no approval UI | Negotiated waits | Walk pending |
| Other MCP hosts | Approval or resource read | Negotiated waits | If supported |

Use available host approval; otherwise read and follow the resource. Recovery never restarts CI.
For negotiated waits, retain Task handles, honor pollIntervalMs and follow capability refusals.
[Agent plugins](install.md#agent-plugins): setup and run display; [CI facts](../agent/channel.md).
Use `--priority` on issue create, update and list; list accepts a comma-separated set. REST: POST
`/api/issues`, POST `/api/issues/update` (ID in body), GET `/api/issues?priority=high`.
## Run many agents
The tools bridge books a 15m lease. Set `OBERTH_AGENT` to 1–24 ASCII letters, digits, dots,
hyphens or underscores, starting with a letter or digit. An unset label uses the uplink
identity. Set `OBERTH_ISSUE` to an issue number before launch to link the booking.
Agent calls renew the lease. Background reads leave its expiry and last action unchanged.
After expiry, the next agent call starts a new lease. Exit ends the bridge lease and its sub-leases.
For a subagent, send its label in MCP request metadata `io.oberth/agent`. The bridge
uses one lease per label and keeps the uplink credential and lease tokens in its
HTTPS transport. A lease inherits the uplink's repo scope and cannot renew its certificate.
Audit records show the lease ID, agent and declared issue. An existing local checkout
stays readable when a lease ends.
CLI, channel bridge and Git record the uplink only. Their lease attribution belongs to part 3.
Keep per-agent scoped profiles and private keys. Join an SSH invite or add a local bearer:
`oberth uplink add --identity agent --scope '["<upstream/org/repo>"]' --bearer-file <private-file>`.
Size install/upgrade with `--source-concurrent-runs N` (1..100, default 4) or the chart's
`sourceDelivery.concurrentRuns`. Source delivery and storage scale independently of admission.
Each identity may hold 64 HTTP event waits, 64 native log streams and 64 active MCP Tasks, with four
waits and four streams outside shared pools of max(256,64+N) each.
`observations.retainedPerIdentity` sets Tasks per identity (1..65536, default 1024); owned event
watches with a session reference use that cap per session, other Tasks per identity. At limit times
N, the largest holder's oldest finished Task goes after its first hour. Refusals show usage and time
until a slot opens. Discovery, polling, mutations and CLI waits retain no Tasks. Close unused waits.
Quota follow notices preserve promotion success. Follow them later. Cancel unused Tasks or streams.
## Push, observe and respond
Review the commit and obtain consent, then request CI with `git push oberth HEAD:refs/heads/change
-o oberth.run=1`. Without oberth.run or oberth.resume, pushes are parked (no run). Use the table's
handshake for the versioned skill and references. On upgrade, reconnect and reload or read fresh
resources, or start a fresh conversation. Verify origin, complete manifest, hashes and sizes before
CI. Without MCP Tasks, background `oberth run wait <run>`; `oberth log <run>` shows logs. For
assistance, use `oberth run wait <run> --until held`. See the
[wait guidance](../internal/api/skills/oberth-ci/references/observe.md).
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
