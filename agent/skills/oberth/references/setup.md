# Install, join and connect

Reuse consent; show targets and changes before an unapproved install, commit, push,
promotion or release.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs.
Pass secrets/invitations/recovery material by private-file path; never read or paste contents.

Check `oberth version`; if absent, with consent: `sh <skill-directory>/fetch-oberth`.
Use the absolute executable path printed by fetch-oberth or `command -v oberth`.
Reject a checkout executable or a relative path.
Fetcher needs curl/wget, openssl, sha256sum/shasum; embeds its key. Replace with:
`sh <skill-directory>/fetch-oberth --force <version>`.
Never change prerequisites, trust stores, agent settings, global Git or SSH configuration.

Reuse installation/repository/identity. Otherwise ask which kube context; never choose one:

1. Review `oberth install --context <context> --dry-run`.
   Show target/address/images/store/files written.
2. Apply after consent: `oberth install --context <context> --yes`.
   Show phases/profile/CA pin/SSH fingerprint/deploy key/next action.
   Ask to add the write deploy key and save backup.agekey off-machine.
   Show both printed Web view lines verbatim, including the sign-in command.
3. Bind with `oberth repo add <forge-url>`. Use its SSH URL, user and path:
   `ssh://<user>@<forge>/<path>/<repository>.git`.
   `git@<forge>:<path>` starts at root; `git@<forge>:~/<path>` at its home.
   `<user>@<forge>:<path>` starts in that user's home.
   Show credential-free URL, repo, remote and push line.
   Exit 3: show deploy-key remedy and wait. Empty forge: ask for a first push with forge access,
   then retry; deploy key is in-cluster.
4. `oberth invite --repo <upstream/org/repo>` grants one repository; show scope, expiry, path.
   `oberth invite <upstream>` grants all repositories there, including upstream-wide issues.
5. `oberth join <invitation-file>`: show identity, scope, profile, repository binding, push line
   and absolute stdio connection line.

Use `--url` and `--ssh-port` on install only for mapped ports; review/apply alike.
`oberth whoami --profile <uplink>` shows local identity without keys; scope/revocation is unchecked.
Install/join pins server keys. Repin with `--known-hosts` on repo add, never forge keys.
If `.oberth/` is absent, use `oberth init`, review YAML and get commit consent before pushing.
Show join's stdio line verbatim: register exactly its absolute executable path in the
`oberth mcp --profile <uplink-profile>` line.
Plugins supply this skill, not an MCP server entry. Register:
Claude Code: `claude mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
Codex: `codex mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
agy: `agy mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
Bridge uses joined uplink/checkout binding; refuses administrator profiles.
Use CLI until connected; do not edit host settings.
Codex push: ask for `workspace-write` with setting
`sandbox_workspace_write.network_access` true and setting
`sandbox_workspace_write.writable_roots` containing only join's profile directory.
Git helper writes temporary host-key snapshots beside join's `ssh.config`.
Keep sandboxing enabled; see "Connect an agent".

Claude Code's run box uses `~/.local/bin/oberth` and the joined checkout's profile.
For another path or starting directory, ask to run
`/plugin configure oberth@oberthci`: set executable and uplink profile from join; leave runs blank
for three. Codex: enable Custom status line in `/experimental`, restart and select Oberth runs
in `/statusline`.
agy (optional): ask to set `statusLine.type` to `command`, `statusLine.command` to
`OBERTH_PROFILE=<uplink> <absolute-oberth-path> statusline --limit 3` for run box rows.
Claude Code: clear CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS=0 and
CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1; start a new session and rediscover/attach.

Use host skill approval, otherwise read its resource.
Keep Task handles; follow wait-capability refusals. Channels are optional.
`oberth unseal` uses the selected profile's recovery file. Show only status and remedy.
Never run commands inside the server Pod or read its storage or environment.
