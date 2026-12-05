# Install, join and connect

Reuse consent for the same change; show concrete targets and changes before an unapproved install,
commit, push, promotion or release.
Repeated not ready results never authorize an upgrade, rollback or restart.
Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs.
Pass secrets, invitations and recovery material by private-file path; never read or paste contents.

Check `oberth version`; if absent, after consent use `sh <skill-directory>/fetch-oberth`.
Use the absolute executable path printed by fetch-oberth or returned by `command -v oberth`.
Reject a checkout executable or a relative path.
Fetcher requires curl/wget, openssl and sha256sum/shasum; its public key is embedded.
No checkout or machine configuration is needed. A reviewed replacement uses
`sh <skill-directory>/fetch-oberth --force <version>`.
Do not install prerequisites, change trust stores, agent settings, global Git or SSH configuration.

Reuse existing installation, repository and identity; otherwise follow this order.
Ask which kube context; never choose one:

1. Review `oberth install --context <context> --dry-run`.
   Show whole target, address, images, store and files written.
2. Apply after consent: `oberth install --context <context> --yes`.
   Show phases, profile, CA pin, SSH fingerprint, deploy key and next action.
   Ask the person to add the deploy key with write access and save backup.agekey off this machine.
   Show both printed Web view lines verbatim, including the sign-in command.
3. Bind with `oberth repo add <forge-url>`. Use the forge's given SSH URL, user and path:
   `ssh://<user>@<forge>/<path>/<repository>.git`.
   `git@<forge>:<path>` starts at root; `git@<forge>:~/<path>` at its home.
   Another user's relative path in `<user>@<forge>:<path>` starts in that user's home.
   Show credential-free URL, registered repository, remote and push line.
   Exit 3: show deploy-key remedy and wait. If the forge repo is empty, ask the person to push its
   first commit using their forge access, then retry; the deploy key is in-cluster.
4. `oberth invite --repo <upstream/org/repo>` grants one exact repository; show scope, expiry, path.
   `oberth invite <upstream>` grants all repositories there, including upstream-wide issues.
5. `oberth join <invitation-file>`: show identity, scope, profile, repository binding, push line
   and absolute stdio connection line.

Use `--url` and `--ssh-port` on install only for mapped ports; keep review and apply identical.
`oberth whoami --profile <uplink>` shows local identity without keys; scope/revocation is unchecked.
Install/join pins server keys; use `--known-hosts` on repo add to repin, never with forge keys.
If `.oberth/` is absent, use `oberth init`, review YAML and obtain commit consent before pushing.
Show join's stdio line verbatim: register exactly its absolute executable path in the printed
`oberth mcp --profile <uplink-profile>` line.
Plugins supply this skill, not an MCP server entry.
Register once:
Claude Code: `claude mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
Codex: `codex mcp add oberth -- <absolute-oberth-path> mcp --profile <uplink>`.
Bridge uses the joined uplink or checkout binding and refuses administrator profiles.
Use CLI until connected; do not edit host settings yourself.

After join, explain that Claude Code's run box uses `~/.local/bin/oberth` and this checkout's joined
profile. If join printed another path or the host starts elsewhere, ask the person to run
`/plugin configure oberth@oberthci`: set executable and uplink profile from join; leave runs blank
for three. In Codex enable Custom status line in `/experimental`, restart and select Oberth runs
in `/statusline`.
MCP host floor: Claude Code 2.1.331+, interactive terminal main conversation, v2 runtime, direct
Anthropic connection, feature flags and MCP skills enabled; Fable, Opus 4.8, Sonnet 5, Haiku 5.5+.
Pro/Max/Ultra qualify; Team/Enterprise need org enablement. One-shot, SDK and cloud use CLI.
Other hosts need equivalent skill loading, Tasks and forms; otherwise upgrade or use CLI.
For a sealed store use `oberth unseal`; selected profile supplies the recovery file. Show only
status and remedy. Never run commands inside the server Pod or read its storage or environment.
