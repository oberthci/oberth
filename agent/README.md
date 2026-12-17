# Oberth agent client

The agent client runs on macOS and Linux and connects to an Oberth server on Linux. The run box
uses the fetcher's install and the joined checkout's uplink profile unless its options name the
absolute executable path and uplink profile printed by `oberth join`; keep the executable outside
a checkout. The box shows up to `runs` runs, three by default or when blank, none at 0. The person
has `/oberth-runs`; the model uses the `oberth mcp` bridge and its versioned server CI skill, and the plugin
registers no model tools (they would share the bridge's server name).
For several upstreams, set **Uplink profile** (`profile`) to the comma-separated joined
profile names, for example `work,personal`. The box and `/oberth-runs` merge them newest
first with one total row limit; blank uses the environment or joined checkout selection.
The panel reads recent runs every 15 seconds without overlapping rounds. `/clear` pauses polling;
the next prompt, command or prompt render resumes it without restarting the host. Host Tasks supply completion notices.

The run box requires a host with function-hook modules and the `atom`, `read`
and `update` state API, with plugin validation and test harness support.

The standalone fetcher needs curl or wget, the `openssl` command, and sha256sum
or shasum. The curl, `openssl` (LibreSSL) and shasum supplied by macOS meet these prerequisites. The
fetcher verifies the signed release before installing it into the user bin
directory; fetching does not execute the downloaded client.

The bootstrap skill owns installation and joining. After discovery, use host approval to load the server-owned
oberth-ci skill when available; otherwise read its resources and follow them. After upgrades,
reconnect and reload or read fresh resources; old prose can persist in host context.
Both plugin manifests are versioned together. Neither registers an MCP server: only join knows the
verified absolute executable and scoped uplink profile. Use the registration commands in the installed
skill, then load the server's complete versioned manifest. The installed skill also carries CLI
wait, hold/fix/resume and promotion guidance for hosts without MCP Tasks; no checkout is required.

Codex's default sandbox can block `git push` before Oberth sees it. Ask the person to start a
push session with workspace writes, network access and the joined profile directory writable:

```sh
codex exec --sandbox workspace-write -c sandbox_workspace_write.network_access=true \
  --add-dir <joined-profile-directory> "<task>"
```

Use the directory containing join's `ssh.config`: the Git helper writes temporary host-key snapshots
there. Grant that directory alone, not the whole configuration tree. This keeps the filesystem
sandbox enabled; these permissions apply only to this session. For interactive use, omit `exec`.
Git may warn that a protected local tracking ref could not be updated; use Oberth's push receipt
for the run ID. Reuse the joined remote and credentials.
See [Codex network access and writable roots](https://learn.chatgpt.com/docs/config-file/config-reference).
