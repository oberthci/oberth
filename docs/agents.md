# Connect an agent
An uplink is an authenticated agent identity, separate from the administrator; pipeline declarations
cannot widen its access. Use the [agent skill](../agent/skills/oberth/SKILL.md) for setup.
## Install, invite and join
Choose the Kubernetes context and follow [install review](install.md#review-and-install). Reuse
consent for that change; show deploy key, next actions and private recovery copies. Administrators:
`oberth invite --repo <upstream/organization/name>` invites to one repository; `invite <upstream>`
covers that upstream. Register repos with the [verified fingerprint](install.md). Join binds no
fresh clone: `oberth join <invitation-file>`, then `oberth repo list` and `oberth repo add
<forge-url>`. This selects a visible registered repo and pins join's SSH host keys, printing `bound:
<upstream>/<organization>/<repository>`. `--upstream <name>` must match; `--known-hosts <file>`
replaces pins. A missing repo prints the administrator's registration command and:
`Repository is not available in this uplink's scope.`
`Ask an administrator to register it and check this uplink's scope.`
Show invitation scope, expiry and path, never contents. Unused invitations last at most
seven days; shorten with `--expires 1h`. Invite again for a new file; join removes spent files. For
another installation, use a fresh clone or explicitly rebind with `oberth repo add <forge-url>`. An
admin profile stays selected; select the joined profile for tools and pushes, never admin:
`OBERTH_PROFILE=<uplink-profile> oberth repo list`
`OBERTH_PROFILE=<uplink-profile> oberth repo add <forge-url>`
`oberth whoami --profile <uplink-profile>` shows saved identity, scope, server and Git
repo from owner-private `installation.json`, without live checks; older fields may be blank. `oberth
commit status <ref>` shows CI; `oberth renew` renews within its permitted renewal period.
## Connect the tools
MCP connects agent tools over stdio. Register the absolute command printed by join:
`<absolute-oberth-path> mcp --profile <uplink-profile>`. Use that uplink profile verbatim.
Never substitute a bare name or checkout file; admin profiles are refused.
The profile pins HTTPS trust; no private-CA edits or key paths are needed.
Use CLI commands until tools connect; missing profile selection gives setup guidance.
The server, enrollment and standalone CLI use MCP 2026-07-28; the bridge also accepts 2025-06-18.
Codex CLI 0.177.x needs no Tasks; waits block ≤600s; set `mcp_servers.oberth.tool_timeout_sec`=900.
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
[Agent plugins](install.md#agent-plugins): setup and run display; [CI facts](../agent/channel.md).
Choose issue priority: high = P1 (broken, insecure, data at risk); medium = P2 and what the owner
asks now; low = minor findings. File low findings; never drop them. Default: medium.
Use `--priority` on issue create, update and list; list accepts a comma-separated set.
REST: POST `/api/issues`, POST `/api/issues/update` (ID in body), GET `/api/issues?priority=high`.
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
After reviewing the commit and obtaining consent, request CI with `git push oberth
HEAD:refs/heads/change -o oberth.run=1`; without oberth.run or oberth.resume, pushes are parked (no
run). Approve/load the versioned oberth-ci server skill and references. Resource reads do not
activate skills. Verify origin, complete manifest, hashes and sizes before CI. On upgrade,
reconnect/reload or start a fresh conversation. Without MCP Tasks, run `oberth run wait <run>` in
the background; `oberth log <run>` shows logs. Also use `oberth run wait <run> --until held` for
assistance; read state after a timeout.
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
Authenticated authority classes only: yes still requires live credentials, repository scope,
ownership and service policy; no refuses the class. Scoped columns use repository scope; :push stays
restricted even with admin set. Metrics-only and unauthenticated callers cannot use any tool.
Hidden installation tools are included. SSH keys, bearer and certificates do not widen these
classes; the repair table names open fixes for currently refused :push actions.

| Tool | Uplink | Scoped uplink | Admin | Scoped admin | :push | Metrics |
| --- | --- | --- | --- | --- | --- | --- |
| access_allow | yes | yes | yes | yes | no | no |
| access_dismiss | no | no | yes | no | no | no |
| access_list | yes | yes | yes | yes | no | no |
| access_revoke | no | no | yes | no | no | no |
| admin_access_list | no | no | yes | no | no | no |
| admin_audit_record | no | no | yes | no | no | no |
| admin_idle | no | no | yes | no | no | no |
| admin_public_identity | no | no | yes | no | no | no |
| admin_readiness | no | no | yes | no | no | no |
| admin_version | no | no | yes | no | no | no |
| audit_list | no | no | yes | yes | no | no |
| client_renew | yes | yes | yes | yes | yes | no |
| commit_status | yes | yes | yes | yes | yes | no |
| commit_wait | yes | yes | yes | yes | yes | no |
| events_wait | yes | yes | yes | yes | no | no |
| issue_append | yes | yes | yes | yes | yes | no |
| issue_close | yes | yes | yes | yes | no | no |
| issue_create | yes | yes | yes | yes | no | no |
| issue_delete | yes | yes | yes | yes | no | no |
| issue_get | yes | yes | yes | yes | yes | no |
| issue_get_many | yes | yes | yes | yes | no | no |
| issue_import | no | no | yes | no | no | no |
| issue_list | yes | yes | yes | yes | no | no |
| issue_lock | yes | yes | yes | yes | no | no |
| issue_reopen | yes | yes | yes | yes | no | no |
| issue_update | yes | yes | yes | yes | no | no |
| promote | yes | yes | yes | yes | no | no |
| promote_retry | yes | yes | yes | yes | no | no |
| promote_status | yes | yes | yes | yes | no | no |
| promotion_list | yes | yes | yes | yes | no | no |
| publication_abandon | no | no | yes | no | no | no |
| publication_list | yes | yes | yes | yes | no | no |
| publish_retry | yes | yes | yes | yes | no | no |
| receive_outbox | no | no | yes | yes | no | no |
| repo_add | no | no | yes | no | no | no |
| repo_archive | no | no | yes | no | no | no |
| repo_key_remove | no | no | yes | no | no | no |
| repo_key_rotate | no | no | yes | no | no | no |
| repo_key_show | no | no | yes | no | no | no |
| repo_list | yes | yes | yes | yes | yes | no |
| repo_remove | no | no | yes | no | no | no |
| repo_unarchive | no | no | yes | no | no | no |
| repo_verify | no | no | yes | no | no | no |
| run_cancel | yes | yes | yes | yes | no | no |
| run_check | yes | yes | yes | yes | no | no |
| run_get | yes | yes | yes | yes | yes | no |
| run_hold_abandon | yes | yes | yes | yes | no | no |
| run_hold_claim | yes | yes | yes | yes | yes | no |
| run_hold_exec | yes | yes | yes | yes | yes | no |
| run_hold_list | yes | yes | yes | yes | yes | no |
| run_hold_stats | yes | yes | yes | yes | no | no |
| run_list | yes | yes | yes | yes | yes | no |
| run_logs | yes | yes | yes | yes | yes | no |
| run_next | yes | yes | yes | yes | no | no |
| run_patch | yes | yes | yes | yes | yes | no |
| run_purge | no | no | yes | no | no | no |
| run_rerun | yes | yes | yes | yes | no | no |
| run_resume | yes | yes | yes | yes | yes | no |
| run_wait | yes | yes | yes | yes | yes | no |
| schedule_list | yes | yes | yes | yes | no | no |
| schedule_pause | no | no | yes | yes | no | no |
| schedule_resume | no | no | yes | yes | no | no |
| schedule_trigger | no | no | yes | yes | no | no |
| secret_put | no | no | yes | no | no | no |
| sync | yes | yes | yes | yes | no | no |
| sync_status | yes | yes | yes | yes | no | no |
| system_status | yes | yes | yes | yes | no | no |
| uplink_add | no | no | yes | no | no | no |
| uplink_cert | no | no | yes | no | no | no |
| uplink_invite | no | no | yes | no | no | no |
| uplink_list | no | no | yes | no | no | no |
| uplink_revoke | no | no | yes | no | no | no |
| uplink_rotate | no | no | yes | no | no | no |
| uplink_scope | no | no | yes | no | no | no |
| upstream_add | no | no | yes | no | no | no |
| upstream_list | no | no | yes | no | no | no |
| upstream_provide_key | no | no | yes | no | no | no |
| upstream_remove | no | no | yes | no | no | no |
| workflow_capability_get | yes | yes | yes | yes | no | no |
| workflow_capability_grant | no | no | yes | no | no | no |
| workflow_capability_revoke | no | no | yes | no | no | no |

For :push, each repair action has the following answer under the service's current guards:

| Repair action | :push | Reason |
| --- | --- | --- |
| Wait until held | yes | Own visible run; terminal also returns. |
| Hold list | yes | Passive read of own run's live holds. |
| Claim | yes | Opens own hold; attribution grants nothing. |
| Exec | yes | Own eligible hold; no secret step may follow. |
| Resume | yes | Own eligible hold; no secret step may follow. |
| Release | no | Requires uplink authority; see #2524. |
| Cancel own run | no | Requires uplink authority; see #2524. |
| Own events | no | Requires uplink authority; see #2530. |
| Renew | no | Requires uplink authority; see #2534. |
| Read issue of branch | no | Requires own live claim; branch name is insufficient. |

A coordinator-owned claim still refuses the lane's issue read. `TestPushIdentityRepairLifecycle`
pins both parallel failures, the following secret step, exact notices and refusals; its control
completes both repairs. `TestPushBranchIssueReadNeedsOwnClaim` pins coordinator/own-claim reads.
