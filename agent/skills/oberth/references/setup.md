# Install, join and connect

Reuse consent; show targets and changes before an unapproved install, commit, push,
promotion or release.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs.
Pass secrets, invitations and recovery material by private-file path; never read or paste contents.

Check `oberth version`; if absent, with consent use `sh <skill-directory>/fetch-oberth`.
Use the absolute executable path printed by fetch-oberth or returned by `command -v oberth`.
Reject a checkout executable or a relative path.
Fetcher needs curl/wget, openssl and sha256sum/shasum; embeds its public key. Replacement:
`sh <skill-directory>/fetch-oberth --force <version>`.
Do not install prerequisites, change trust stores, agent settings, global Git or SSH configuration.

Reuse installation, repository and identity. Otherwise ask which kube context; never choose one:

1. Review `oberth install --context <context> --dry-run`.
   Show target, address, images, store and files written.
2. Apply after consent: `oberth install --context <context> --yes`.
   Show phases, profile, CA pin, SSH fingerprint, deploy key and next action.
   Ask to add the deploy key with write access and save backup.agekey off-machine.
   Show both printed Web view lines verbatim, including the sign-in command.
3. Bind with `oberth repo add <forge-url>`. Use its SSH URL, user and path:
   `ssh://<user>@<forge>/<path>/<repository>.git`.
   `git@<forge>:<path>` starts at root; `git@<forge>:~/<path>` at its home.
   Another user's relative path in `<user>@<forge>:<path>` starts in that user's home.
   Show credential-free URL, repository, remote and push line.
   Exit 3: show deploy-key remedy and wait. Empty forge: ask for a first push with forge access,
   then retry; the deploy key is in-cluster.
4. `oberth invite --repo <upstream/org/repo>` grants one repository; show scope, expiry, path.
   `oberth invite <upstream>` grants all repositories there, including upstream-wide issues.
5. `oberth join <invitation-file>`: show identity, scope, profile, repository binding, push line
   and absolute stdio connection line.

Use `--url` and `--ssh-port` on install only for mapped ports; review and apply identically.
`oberth whoami --profile <uplink>` shows local identity without keys; scope/revocation is unchecked.
Install/join pins server keys; use `--known-hosts` on repo add to repin, never with forge keys.
If `.oberth/` is absent, use `oberth init`, review YAML and get commit consent before pushing.
Show join's stdio line verbatim: register exactly its absolute executable path in the printed
`oberth mcp --profile <uplink-profile>` line.
Plugins supply this skill, not an MCP server entry. Register once:
Claude Code: `claude mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
Codex: `codex mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
Bridge uses the joined uplink or checkout binding and refuses administrator profiles.
Use CLI until connected; do not edit host settings yourself.
Codex push: ask for `workspace-write` with setting
`sandbox_workspace_write.network_access` true and setting
`sandbox_workspace_write.writable_roots` containing only join's profile directory.
Git helper writes temporary host-key snapshots beside join's `ssh.config`.
Keep sandboxing enabled. The [agent guide](../../../README.md) shows the command.

Claude Code's run box uses `~/.local/bin/oberth` and this checkout's joined
profile. If join printed another path or the host starts elsewhere, ask to run
`/plugin configure oberth@oberthci`: set executable and uplink profile from join; leave runs blank
for three. Codex: enable Custom status line in `/experimental`, restart and select Oberth runs
in `/statusline`.
Claude Code: clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and
CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1; start a new session and rediscover/attach.

Use host skill approval when offered; otherwise read its versioned resource.
Keep Task handles and follow wait-capability refusals; channels are optional.
To unseal use `oberth unseal`; selected profile supplies the recovery file. Show only
status and remedy. Never run commands inside the server Pod or read its storage or environment.
