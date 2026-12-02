# Connect an agent
An uplink is an authenticated agent identity, separate from the administrator; pipeline declarations
cannot widen its access. Use the [agent skill](../agent/skills/oberth/SKILL.md) for setup.
## Install, invite and join
The person chooses the Kubernetes context. Follow [install review](install.md#review-and-install).
Reuse consent for that concrete change; show deploy key, next actions and private recovery copies.
An administrator invites an upstream, granting access to all its repositories:
```sh
oberth invite <upstream>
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
The checkout uses the uplink for pushes; name that profile in the agent connection, never admin
credentials. After consumed-invitation failure, expiry or revocation, get a fresh invitation.
`oberth commit status <ref>` shows CI; `oberth renew` renews within its permitted renewal period.
## Connect the tools
MCP (Model Context Protocol) connects the agent's tools through the standard-input/output bridge
`oberth mcp`. Join prints its absolute executable path with the uplink profile explicitly selected:
`<absolute-oberth-path> mcp --profile <uplink-profile>`. Register exactly that line. `oberth mcp`
refuses to start with an administrator profile. The host launches that process; it needs no
private-CA trust edit or client-key paths. Do not substitute a bare executable name or a file from
the checkout. Keep using CLI commands until the tools are connected.
The bridge uses the selected CLI profile and its pinned HTTPS trust. Without a profile it gives
setup instructions and no tools; it does not try another installation.
Only MCP 2026-07-28 is supported, including enrollment and standalone CLI calls.
The complete host floor is Claude Code 2.1.331+ in the interactive terminal main conversation,
v2 runtime, direct Anthropic connection, feature flags and MCP skills enabled; Fable, Opus 4.8,
Sonnet 5, Haiku 5.5 or later. Pro/Max/Ultra qualify; Team/Enterprise need organization enablement.
One-shot, SDK and cloud sessions are outside this floor. Other hosts need equivalent skill loading,
Tasks and form interaction. Tasks support alone (2.1.304) is insufficient.
Clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1,
then start a new session and rediscover/attach. Keep the same server name, transport, command/URL,
args, env, headers and timeout for same-session recovery. Otherwise read durable state and attach
afresh. Recovery never restarts CI. Unsupported hosts must upgrade or use the standalone CLI.

The optional [agent plugins](install.md#agent-plugins) add a run box and run/watch commands.

## Run many agents
Give each agent its own scoped uplink identity and private key/profile; never share credentials.
Use `oberth invite <upstream>` and join once per agent, or provision each identity with
`oberth uplink add --identity <agent> --scope '["<upstream>"]' --bearer-file <private-file>`.
Bearer issuance is a local identity write; invitations also support separate SSH keys/profiles.
Set install/upgrade `--source-concurrent-runs N` to the expected concurrent agent count (1..100,
default 4), or chart `sourceDelivery.concurrentRuns`. This also sizes source delivery; admission
stays independent. For 100 agents, source archives require at least 24Gi data storage.
Each identity may hold 64 HTTP event waits, 64 native log streams and 64 active MCP Tasks.
Each identity gets four waits and four streams outside shared pools of max(256,64+N) each.
At 1024N retained Tasks, evict the largest holder's oldest finished Task; never live/unsettled.
Each identity retains at most 1024 Tasks. Live Tasks have no global cap or background observer.
MCP discovery allocates no session. Close unused waits/streams and cancel unused Tasks. Renewal and
client/session headers keep the same identity's share; extra agents need separate identities.
## Push, observe and respond
After reviewing the commit and obtaining consent, request CI with
`git push oberth HEAD:refs/heads/change -o oberth.run=1`. Without that option a push is parked:
no run starts. Approve and load the versioned oberth-ci server skill and its references.
Resource reads do not activate skills. Upgrade: reconnect and reload, or start a fresh conversation.
Verify its origin, complete manifest, hashes and sizes before continuing CI.
Without tools, follow `oberth log <run>` in a background shell, then `oberth run wait <run>`.
Exit zero means the wait completed; read the verdict.
## Evidence, promotion and release
Paste canonical bridge display blocks verbatim; without tools, paste public CLI run output whole.
Keep reasons complete, native detail separate, and accepted objects distinct from tested commits.
Assisted or resumed runs are never evidence; obtain a fresh unassisted pass for the exact commit.
After consent, follow [agent promotion](releasing.md#agent-promotion) and
[project releases](releasing.md#release-your-project). Show the resulting default commit's CI and
publication facts. Resolve lost mutation replies from durable state.
## Fix a held step or retry a terminal failure
Use the [operations procedure](operations.md#wait-retry-and-assist) and versioned
[fix/resume guidance](../internal/api/skills/oberth-ci/references/fix-resume.md) for these distinct
flows. Held-step assistance is enabled for explicit opt-in runs under the secret-route guards.
