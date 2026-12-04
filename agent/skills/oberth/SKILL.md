---
name: oberth
description: Fetch, install and join Oberth, connect MCP, follow CI and fix held steps.
---
Use the public CLI and connected tools. Reuse consent already given for the same change. Show the
concrete target and changes before an unapproved install, commit, push, promotion or release.
Repeated not ready results never authorize an upgrade, rollback or restart. Inspect the reported
component and remedy; keep observing runs in flight. Maintenance needs explicit authorization for
its target and changes after reviewing active runs. Secrets, invitations and recovery material enter
commands by private-file path; never read or paste their contents.

Check the trusted user installation with `oberth version` ; if absent, after consent run
`sh <skill-directory>/fetch-oberth` .
Run every command below using the absolute executable path printed by fetch-oberth or returned by
`command -v oberth` .
Reject a checkout executable or a relative path. The fetcher needs curl or wget, openssl, and
sha256sum or shasum. It carries its release public key; no checkout or machine configuration is
needed. Use `sh <skill-directory>/fetch-oberth --force <version>` only for a reviewed replacement.
Do not install prerequisites, change the trust store, edit agent settings, or change global Git or
SSH configuration.

First run in order; reuse an existing installation, repository or identity.
Ask the person which kube context; never pick one:

1. Review the chosen context with `oberth install --context <context> --dry-run`.
   Show the whole target, address, images, store and files written.
2. Apply after consent: `oberth install --context <context> --yes`.
   Show phases, profile, CA pin, SSH fingerprint, deploy key and next action.
   Ask them to add the deploy key with write access and save backup.agekey off this machine.
   Show both printed Web view lines verbatim, including the sign-in command.
3. Bind this checkout: `oberth repo add <forge-url>`. Use the forge's own SSH URL as given,
   with its user and path: `ssh://<user>@<forge>/<path>/<repository>.git`.
   `git@<forge>:<path>` starts at root; `git@<forge>:~/<path>` starts at its home.
   In `<user>@<forge>:<path>`, another user's relative path starts in that user's home.
   Show the credential-free URL, registered repository, remote and push line.
   Exit 3: show the deploy-key remedy and wait. For an empty forge repository, ask the person
   to push its first commit with their own forge access, then retry; the deploy key is in-cluster.
4. Invite the agent: `oberth invite --repo <upstream/org/repo>`. Show scope, expiry and path only.
5. Join: `oberth join <invitation-file>`. Show identity, scope, profile, repository binding,
   push line and printed absolute stdio connection line.

`oberth invite --repo <upstream/org/repo>` grants one exact repository.
`oberth invite <upstream>` grants every repository there, including upstream-wide issues.

Use `--url` and `--ssh-port` on install only for mapped ports; keep them identical between review
and apply.
`oberth whoami --profile <uplink>` shows local identity without keys; scope/revocation is unchecked.
Install/join pins server keys; use `--known-hosts` on repo add to repin, never with forge keys.
If `.oberth/` is absent, run `oberth init` , review the YAML and obtain consent for its commit
before pushing.
Show the stdio line from join verbatim to the person: register exactly its absolute executable path
in the printed `oberth mcp --profile <uplink-profile>` line.
Plugins supply this skill, not an MCP server entry.
Show the person how to register the joined bridge once:
Claude Code: `claude mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
Codex: `codex mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
The bridge uses that joined uplink or the checkout binding; it refuses administrator profiles.
Keep using the CLI until those tools are connected. Do not edit host settings yourself.
Right after join, tell the person how Claude Code's run box finds the CLI: it uses
`~/.local/bin/oberth` and, in this checkout, the joined profile.
If join printed another path, or Claude Code starts outside this checkout, ask them to run
`/plugin configure oberth@oberthci` and set executable to the path in the join line, profile to the
uplink profile that line names, and leave runs blank for three.
In Codex enable Custom status line in `/experimental`, restart; pick Oberth runs in `/statusline`.
After connecting, use server/discover and skills/list, then approve the originating server's
complete oberth-ci manifest.
Load that versioned server skill and its references before CI work; it owns observation, held-step
fix/resume, display and promotion.
Request CI with -o oberth.run=1; add -o oberth.assist=1 only when live fix/resume is intended.
Without MCP Tasks (including "Observation Tasks are required."), read and follow the installed
[CLI procedure](references/cli.md). It covers observation and live holds without a repo checkout.
For enabled assistance, fix in the held step, rerun and repeat; read the complete combined patch
at the last hold before final resume and confirm its sha256 against the final run_get patch_digest.
Apply and verify at base_commit. Show the complete patch to the person for review before committing.
Make ONE fix commit; push with -o oberth.run=1 for fresh unassisted RF.
A green run with assist available but unused promotes directly; -o oberth.assist=0 opts out.
After holds or fixes, only RF's exact pass promotes; never commit or push between live fixes.
assist_count counts attempted interventions, including no-exec resume and unknown dispatch.
Refusals without rerun dispatch count zero. Native deadlines allow arming; read remaining time.
For binary changes, revert the binary change before release. Passed before patch means stale.
Never print secrets, credential files or the environment during assistance.
Assisted or resumed runs never promote. Assist opt-in alone with all steps passing and no
interventions stays ordinary evidence; zero assist_count alone is insufficient. Read the verdict.
Uplink promotion requires uplinks_may_promote: true in default-branch .oberth/promotion.yaml.
If refused, ask an administrator to promote the exact commit or enable that policy; never bypass it.
A resources/read call alone does not activate it. On an upgrade, reconnect and explicitly reload the
new skill, or start a fresh conversation.
Unknown old URIs or hash, size or frontmatter mismatches require rediscovery and approval before
continuing.
MCP host floor: Claude Code 2.1.331+, interactive terminal main conversation, v2 runtime, direct
Anthropic connection, feature flags and MCP skills enabled; Fable, Opus 4.8, Sonnet 5, Haiku 5.5+.
Pro/Max/Ultra qualify; Team/Enterprise need org enablement. One-shot, SDK and cloud use CLI.
Other hosts need equivalent skill loading, Tasks and forms; otherwise upgrade or use the CLI.
Clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1;
start a new session and rediscover. Recovery never restarts CI.
Keep origin and manifest identity attached to the loaded skill.
For a sealed store use `oberth unseal` ; the selected profile supplies the recovery file. Show only
status and remedy.
Never run commands inside the server Pod or read its storage or environment.
