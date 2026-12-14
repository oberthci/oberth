# Oberth
Oberth is a thin CI/CD front door over Kubernetes and Argo Workflows. You push a commit; Oberth
checks your repository's workflow YAML and runs it. It never schedules, queues, orders or
rate-limits runs; Argo runs them. CI builds and tests each change; CD delivers the tested commit.
Oberth runs on your cluster, for you and your agents.
## First green build
Start with your Kubernetes context, Git, and a checkout with `.oberth/build.yaml` committed.
A forge stores your upstream Git repository. [Pipelines](docs/pipelines.md): `oberth init` supplies
a starter. Replace angle-bracket placeholders. For an existing cluster, follow the
[second-installation procedure](docs/install.md#a-second-installation-in-the-same-cluster).

0. Get the CLI on macOS or Linux (requires curl, OpenSSL and a SHA-256 tool):

       curl -fsSLO \
         https://raw.githubusercontent.com/oberthci/oberth/main/agent/skills/oberth/fetch-oberth
       sh fetch-oberth
       export PATH="$HOME/.local/bin:$PATH"
       oberth version
   The script comes from `main` over HTTPS; it verifies release checksums with its pinned key
   and checks the binary and release record against them. See [installation](docs/install.md).
   The export applies to this shell; for future macOS zsh login shells, add it to `~/.zprofile`.

1. Install. Supply the reachable HTTPS address, read the review and confirm when ready:
   ```sh
   oberth install --context <context> --url <https-url>
   ```
   With `--context`, omitted connection settings use defaults; no address prompt appears.
   Add `--ssh-port <port>` if the default is unreachable. Give the printed public deploy key forge
   write access. Copy `backup.agekey` off-machine privately. Install saves your administrator
   profile: connection details, credentials and server SSH host keys used by `repo add`.

2. Register the repository and bind this checkout, with the forge's own SSH URL:
   ```sh
   oberth repo add <forge-url>
   ```
   Use `--upstream <name> --dedicated-key` for repo keys; add public keys with write access; retry.
   Admins: `oberth repo key show <repo>` (also rotate, remove). Lists show keys or refusal remedies.
   Pre-fingerprint keys are validated and adopted once; missing, unsafe or replaced keys refuse use.
   This attempt stops and prints the forge's SSH host fingerprints. Compare one with its official
   SSH documentation or administrator's list, then register and bind the checkout:
   ```sh
   oberth repo add <forge-url> --expected-host-fingerprint <fingerprint>
   ```
   Use `--repin` only after a changed forge key has been independently verified.
   Use the printed repository name; its first component is the upstream. The server pins the forge
   key; it never reads your SSH files.

3. Create an [uplink](docs/agents.md) for the approved upstream. Join with its file:
   ```sh
   oberth invite <upstream>
   oberth join <invitation-file>
   ```
   Join switches this checkout, bound in step 2, to the uplink and keeps your administrator
   profile selected. It binds no other clone; there, run `oberth repo add <forge-url>`.

4. If migrating issues, finish the [issue import](docs/issue-import.md) now, before any
   CI-enabled push can create native issue numbers. Push a branch, then follow its run ID and final
   state: this starts CI on the new installation. Keep the previous installation until import and
   the new CI/release path are verified; switching off its CI is a separate migration decision:
   ```sh
   git push oberth HEAD:refs/heads/change -o oberth.run=1
   oberth log <run>
   oberth run wait <run>
   ```
After CLI setup: eight commands; an agent's separate install review adds one. Port and flag counts:
[installation](docs/install.md#command-counts). `run wait` exits 1 if the run failed or was
cancelled, and 0 if it passed or the wait timed out. Open the printed watch link and
[sign in](docs/operations.md#browser-access) to see steps and logs.
## First release
[Release](docs/releasing.md#release-your-project): commit the publisher, grant secrets as admin,
promote, sync the checkout, wait for passing CI, then release. A matching checkout needs three
commands: `secret put` (if needed), `promote`, `release`. Sync, grants and retries add commands.
## What Oberth does not do
See [security](docs/security.md) and [recovery](docs/install.md#back-up) for the limits.
