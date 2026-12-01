# Install and maintain
Use the [first-build commands](../README.md#first-green-build) on Kubernetes 1.30 or newer.
## Obtain the CLI
Run `sh <skill-directory>/fetch-oberth` from the [trusted skill](../agent/skills/oberth/SKILL.md).
The [fetcher](../agent/skills/oberth/fetch-oberth) and CLI follow only GitHub asset redirects
and verify signed manifests/digests against the pinned key. Missing releases/keys refuse.
Use the printed absolute path. Release base: `https://github.com/oberthci/oberth/releases/download`.
## Review and install
`oberth install --context <context>` asks for missing answers and approval on a terminal, paging a
tall review (Enter). Defaults: `https://<API host>:30443`, SSH 30022; clients must reach them.
Kubeconfig is unchanged. For unattended installation, review before applying:
```sh
oberth install --context <context> --dry-run
oberth install --context <context> --yes
```
`--yes` skips confirmation; keep choices identical between review and apply, including
`--url <https-url> --ssh-port <port>` for mapped ports. Pod defaults and run egress default on
([boundary flags](security.md#what-this-does-not-protect)). Review names context, cluster UID,
namespaces, version, endpoints, browser origins, run cap, store, policies and files. Images:
`oberth install --dry-run --output json` or `oberth install --dry-run --detail`. UID binds recovery.
The CLI checks signatures/digests. The chart includes server, Argo and store. Keep the profile,
SSH fingerprint, deploy key and HTTPS CA pin. Check the endpoint with `oberth system status`.
For bearer browser proxies, add `--web-url https://web.example` on install/upgrade; repeat for each.
Review shows these saved `public.web_urls`; upgrades keep them. Passing flags replaces the list;
`--web-url ''` clears it. Use HTTPS origins with ASCII/punycode hosts, without paths or wildcards.
Follow [repository registration](../README.md#first-green-build) to add the deploy key and verify
the forge fingerprint. Use the forge's SSH URL with its own user and path, such as
`ssh://<user>@<forge>/<path>/<repo>.git`; `<user>@<forge>:<path>` is in its home, `git@` from root.
The server owns the forge pin; the profile's `SSH trust` file pins the Oberth server's SSH keys
(`--known-hosts` replaces it). Exit 3: the deploy key was rejected; add it, retry. Binds `oberth`.
`--upstream <name>` selects an identity with its settings; otherwise reuse a match or host.
Use the printed path for accounts/releases; [bind](agents.md#install-invite-and-join).
## A second installation in the same cluster
Choose another namespace and two unused node ports. The pipeline namespace defaults to
`<namespace>-runs`; `--pipeline-namespace` selects another. For example:
```sh
oberth install --context <context> --namespace second \
  --https-node-port 31443 --ssh-node-port 31022 --dry-run
oberth install --context <context> --namespace second \
  --https-node-port 31443 --ssh-node-port 31022 --yes
```
Endpoints use the API host and chosen ports; `--url`/`--ssh-port` override public mappings. Review
pairs public and node ports. For busy ports, interactive installs ask for another; unattended
commands refuse and name the flag. The profile defaults to `<context>-<namespace>`; `--profile`
selects another. Updates rotate administrator keys and revoke old certificate and push access.
Keep the current profile for updates and rollback. Without a release, answers replace the saved
record; review shows changes. Pending revisions must match saved answers. Keep the profile while its
administrator Secret remains. Hand-made namespaces stay unmarked and outside removal; `default` and
`kube-*` are forbidden. Compatible foreign-owned definitions stay unchanged; review names owners.
Required schema fields and served/storage versions must match our pinned controller. Controller and
workflows use the server namespace as Argo instance ID; default Argo controllers skip them. Our
controller watches only its pipeline namespace. Cluster-wide permission and policy names include
custom namespaces. Rollback preserves shared workflow definitions.
Removing the Argo release keeps them by resource policy; every run object depends on those
definitions. Upgrading with chart defaults replaces the definitions' contents; use versions the
release notes name as compatible. Install and upgrade refuse workflow definitions that would drop
fields this version submits; after their owner upgrades them, run `oberth upgrade --dry-run`.
## Keep the recovery files
Copy `~/.config/oberth/<profile>/`, archives, `backup.agekey` and `recovery` off-machine privately.
Full backups encrypt five installation Secrets and bundled store data; log bodies/index are omitted.
Keep each backup's matching administrator private file, age identity and recovery material apart.
`OBERTH_PROFILE` or `~/.config/oberth/current` selects; joining keeps it. Missing admin keys refuse.
## Agent plugins
Once public, add the Claude Code skill and run box with `/plugin marketplace add oberthci/oberth`
and `/plugin install oberth@oberthci`. Default: fetcher's `~/.local/bin/oberth`, `OBERTH_PROFILE` or
joined checkout profile. Elsewhere, use join's `agent tools: stdio MCP server "oberth"` line:
```sh
claude plugin configure oberth@oberthci --values-stdin <<'JSON'
{"executable":"/absolute/verified/path/from-join","profile":"uplink-profile-from-join","runs":3}
JSON
```
Options take precedence; blank means unset. No profile hides the box. Use the verified executable,
never a checkout file. While a run is active or ended under 10 minutes ago, the box shows up to
`runs` runs (0 to 10; blank is three; none at 0): id, repository, ref, status, steps, time, age,
failed step. `/oberth-runs [--limit=N]` adds why a run failed or was cancelled;
`/oberth-watch <id-or-prefix>` toasts on completion; the model uses the bridge's tools. Update:
`claude plugin marketplace update oberthci`, `claude plugin update oberth@oberthci`, restart. Codex:
`codex plugin marketplace add oberthci/oberth`, then `codex plugin add oberth@oberthci` (skill:
`agent/.codex-plugin/plugin.json`). Register join's bridge line exactly with
`codex mcp add oberth -- <line>` ([setup](agents.md#connect-the-tools)). Enable Custom status line
in `/experimental`, restart, then choose `Oberth runs` in `/statusline`: the box's cells for three
recent runs, refreshed every 15 seconds. No plugin commands or completion toasts; ask for runs.
## Upgrade
When the review shows a schema change, take a storage-level copy of the data volume before applying.
```sh
oberth upgrade --dry-run
oberth upgrade --yes
```
Upgrades require signed releases; local charts use `oberth install --chart <directory>`. For 18→19,
use v0.30.19's verified CLI first. After
upgrading, replace the administrator CLI with that release's verified client and repoint wrappers to
it. Add `--version <version>` to pick it; `--service-port 443` sets in-cluster HTTPS (default 8443).
Offline `--release-dir <directory>` reads signed files or version directories, which override flat
files; invalid directories refuse. Same-schema repair needs both releases under that parent.
Review preserves settings and names changed defaults, schema, revision, images (JSON) and direct
Helm edits. Install/upgrade replace those edits; rollback/repair refuse and name install/upgrade.
Review failed revisions. Finish unlabelled Workflows before upgrading (not adopted). Runs survive
restarts; submission during a controller restart may fail at step start: `oberth run rerun <id>`.
Database backups stay in the profile by version/UTC time; copy off-machine. If the store restarts
sealed, run `oberth unseal`, then repeat the upgrade. Success keeps the three newest copies; failure
keeps recovery files. The record binds cluster UID, revisions, versions and backup digest;
`--no-backup` opts out. Completion/rollback audit versions and revision. Missing receipts do not
undo success; use the printed audit command. Readiness waits up to ten minutes. After a timeout,
wait for `oberth system status` to be ready, then run `oberth upgrade`, which completes a ready
target's record unchanged, or `oberth rollback --yes`. After a schema change, use the [full-backup
restore recipe](#back-up). The automatic database-only archive is not a full installation backup.
Keep it, `backup.agekey` and `rollback.json` in `~/.config/oberth/<profile>/`; copy all off-machine.
Before downgrading, cancel non-terminal resumed runs or wait for them to finish.
An orphaned resumed Workflow needs its `oberth.ci/run-record` finalizer removed by hand.
### v0.30.22 writer policy
Release note: upgrades from v0.30.0 to v0.30.21 reconcile the bundled store's writer policy
using the saved recovery share. Review names the update. Only the exact old text is replaced;
other drift refuses. Upgrades and completions whose recorded source is v0.30.22 or later do
not generate root access for this step.

External stores require their store administrator to update the writer policy before using
v0.30.22 presence checks. Use a store operator session that can run `secretstore check` and
revoke itself. Scope its policy-write access to `sys/policies/acl/<writer_role>`. Use the
configured trusted CA and the installation's `secret_store.writer_role` and
`secret_store.kv_mount` from its server configuration.
GET `/v1/sys/policies/acl/<writer_role>` and compare `data.policy` byte for byte with this text
after substituting `<kv_mount>` (there is no trailing newline):
```hcl
path "<kv_mount>/steps/*" { capabilities = ["create", "update", "delete"] }
path "auth/token/revoke-self" { capabilities = ["update"] }
```
If it differs, inspect and reconcile the operator's policy explicitly; do not overwrite unknown
drift with this recipe. If it is already the following current text, no update is needed.
For the exact old text only, POST `/v1/sys/policies/acl/<writer_role>` with this JSON body,
substituting `<kv_mount>`:
```json
{"policy":"path \"<kv_mount>/steps/+/*\" { capabilities = [\"create\", \"update\", \"delete\", \"list\"] }\npath \"auth/token/revoke-self\" { capabilities = [\"update\"] }"}
```
GET the policy again to confirm the exact current text, then run
`oberth secretstore check --config <config> --ca-file <ca> --token-file <operator-session>`.
Revoke the operator session afterward with POST `/v1/auth/token/revoke-self`.
The administrator's `oberth access list --repo <repo> --kind store_path --json` then reports
presence without reading secret values. Setup and Check continue to refuse unknown drift.

Bundled quorum operations keep their public receipts together with the original saved
`~/.config/oberth/<profile>/recovery`: `writer-policy-setup.json` for upgrade and
`recovery.backup-setup.json` for backup setup. Use that saved share for backup setup even when
`--config` is elsewhere. Both operations check both receipts before issuing authority. A pending
receipt or an active native root generation refuses upgrade during review, before chart apply.
Follow [root cleanup](#back-up), remove the confirmed-clean receipt, then retry upgrade.
## Roll back
Review with `oberth rollback --dry-run`, then `oberth rollback --yes` using the current profile.
Rollback keeps the current key. Schema, cluster UID or revision changes refuse. Reruns resume it.
Without the record, inspect the deployed revision. Offline `--release-dir <directory>` needs signed
source-version files. Before rolling v0.30.19 back to v0.30.18, pause schedules and finish/cancel
every child; verify collection before removing YAML declarations; verify CronWorkflows are gone.
Recreate schedules with the restored release before resuming; startup sync can fail.
## Back up
`oberth backup --out <new-archive-file>` encrypts the database, bundled store data and five
installation Secrets: CA key, forge deploy key, SSH host key, store TLS and administrator public
login keys. The writer checks members while encrypting with the public age recipient.
`oberth-backup-signing` holds that recipient (ConfigMap mismatches refuse) and signs
`<archive>.manifest.json` (name, hashes, digest); the profile keeps `backup_public_key`. Copy both
off-machine unrenamed; save SHA256 separately. Use local hard links; never overwrite. Limit: 1 GiB;
`--dry-run` previews; `--database-only` and pre-upgrade copies omit store data/installation Secrets.
`oberth restore --from <archive> --identity-file <private-age-file> --dry-run` reviews offline.
`oberth backup verify` uses these inputs: `--backup-profile <name>` or `--sha256 <saved-digest>`.
Restore with the same or a newer release. v0.30.17 cannot read archives with forge host pins;
v0.30.18 cannot verify v0.30.19 signed manifests. Keep a verified v0.30.19+ CLI or saved SHA256.
Keep age, administrator and unseal files apart: the archive has neither age identity nor unseal
material. Database-only backups cannot restore store values; keep originals to put again.
`oberth access list --repo <repo> --kind store_path --json` lists paths/steps, never values.
`--output json` warnings exit 0: optional `warning` has `code`, `reason`, `remedy`, optional `id`,
`context`, `detail`; also on standard error; clean and dry-run results omit `warning`.
`oberth backup --directory <dir> --keep 7` prunes verified signed full copies after success
(1–1000), never unsigned copies, other names or links; `--database-only` refuses `--keep`. Signed
`installation_id` is the backup signing public key. Foreign archives refuse without
`--allow-shared-directory`; sharing prunes only this installation's copies.
`oberth backup --print-schedule` prints [CronJob and scoped RBAC](backup-schedule.yaml). Edit image,
PVC and schedule; apply in the Restricted server namespace. No profile, kubeconfig or decryption key
is mounted. The Job retries 503s six times (1–16s waits), with two Pod retries.
`oberth system status` shows backup jobs/missed runs and last success. Bootstrap provisions snapshot
access; legacy stores missing it after root revocation need a store admin (`--token-file`, below).
Rollback keeps `oberth-backup`; schema changes fail the Job until upgrade. For a saved share, set
listener `disable_unauthed_generate_root_endpoints=false`, restart/unseal, run:
`oberth secretstore setup --backup-only --config <config> --ca-file <ca> --unseal-file <share>` OTP
stays in memory. Public `<share>.backup-setup.json` records store/nonce before root generation,
beside the saved recovery share so upgrade and backup setup see each other's receipts. Keep that
share in its writable persistent profile directory; `--config` and CA may be elsewhere.
Setup also checks `<config>.backup-setup.json` and peer receipts in that directory.
Rejected or unfinished attempts need cancellation only. Uncertain replies block setup and upgrade.
Revocation removes the receipt. `DELETE sys/generate-root/attempt` cancels unfinished generation
only. For uncertain issuance, obtain a separate native quorum session; keep OTP/reply private.
`LIST auth/token/accessors`; `POST auth/token/lookup-accessor` with each `accessor`. Coordinate with
root-session owners; `POST auth/token/revoke-accessor` for all other root-policy accessors. Revoke
cleanup access last (`POST auth/token/revoke-self`), remove the receipt, retry, restore listener
`true`, restart/unseal. Lost issued replies/accessors cannot be recovered by nonce.
[Native API](https://openbao.org/docs/api/system/generate-root/). Or use `--token-file <session>`
and revoke it afterward. Grant read/create/update only on `sys/policies/acl/oberth-backup` and
`auth/<auth-mount>/role/oberth-backup`; drift refuses. Restore needs signed matching-schema/protocol
releases, a fresh cluster, new profile and the same namespaces; automatic database-only
archives cannot use this recipe. Use a full installation backup and matching admin/unseal files.
```sh
oberth restore --from <archive> --identity-file <age> --backup-profile <original> \
  --version <source-version> --release-dir <signed-releases> \
  --context <fresh-context> --profile <new-profile> --url <url> \
  --admin-key-file <admin> --unseal-file <share> --yes
```
The server stays stopped until restore passes; five Secrets and values stay. Occupied targets refuse
even with `--yes`. After failure, keep the volume, remove the partial target and use a new profile.
Bundled archives need a snapshot; external-store recovery is operator-owned.
## Unseal after restart
After restart, run `oberth unseal` with the selected profile's `recovery`; never print it. Install
configures the bundled store's static rules/audience. External stores need an operator Pod: run
`oberth secretstore check` or `oberth secretstore setup` with `--config` (server/audience),
`--ca-file` (CA), `--token-file` (private OpenBao operator token). Check reads auth/policies/roles;
setup needs configure access. The administrator profile lacks these files. A Kubernetes login token
is not an OpenBao operator token; external operators supply one and run setup before use.
## Remove an installation
There's no uninstall command: use Helm directly. Set `context`/`namespace`, stop runs and save data,
secret names, values, recovery files and archives privately. Install/upgrade/rollback with Oberth.
First `kubectl delete -f` an applied backup schedule; the chart owns its ServiceAccount.
```sh
helm --kube-context "$context" uninstall oberth -n "$namespace" --wait
```
Helm's pre-delete hook releases this installation's archive finalizers; keep hooks enabled. Rollback
releases them too. Copy needed logs first. Helm removes server, controller, store, permissions,
policies and its installation-created pipeline namespace. Existing namespaces stay. These objects
remain in the server namespace; Helm never owned the five Secrets:

| Object | What remains |
| --- | --- |
| PVC `oberth-data` | Server database; Helm's resource policy keeps it. |
| PVC `data-oberth-store-0` | Bundled store data; its StatefulSet leaves this claim behind. |
| Secret `oberth-admin` | Administrator public keys used to authorize access. |
| Secret `oberth-ca` | Installation CA certificate and private signing key. |
| Secret `oberth-forge-key` | Forge deploy private key and public key. |
| Secret `oberth-ssh-host` | Server SSH host private key and public key. |
| Secret `oberth-store-tls` | Store TLS certificate and private key. |
| Backup ConfigMap and Secret | `oberth-backup` settings; `oberth-backup-signing` private key. |

Save data and keys; choose ONE cleanup. Keep volumes for data; storage class controls reclamation.
Shared workflow definitions stay, including ours; deleting them deletes every installation's runs.
### Installation-created namespace
Pre-existing namespaces stay. Namespace deletion removes everything; first check other workloads.
Created namespaces need matching Helm creation marks and no remaining release Secrets:
```sh
mark='{.metadata.annotations.meta\.helm\.sh/release-name}{"/"}'
mark="$mark"'{.metadata.annotations.meta\.helm\.sh/release-namespace}'
owner=$(kubectl --context "$context" get namespace "$namespace" -o "jsonpath=$mark")
if [ "$owner" = "oberth/$namespace" ] &&
  releases=$(kubectl --context "$context" -n "$namespace" get secrets -l owner=helm -o name) &&
  [ -z "$releases" ]; then
  kubectl --context "$context" delete namespace "$namespace"
fi
```
If either check fails, keep the namespace and use the retained-namespace commands.
### Retained namespace
Keep a pre-existing shared namespace; remove only this installation's claims, Secrets and ConfigMap:
```sh
kubectl --context "$context" -n "$namespace" delete pvc data-oberth-store-0 oberth-data
kubectl --context "$context" -n "$namespace" delete secret oberth-backup-signing \
  oberth-admin oberth-ca oberth-forge-key oberth-ssh-host oberth-store-tls
kubectl --context "$context" -n "$namespace" delete configmap oberth-backup
```
### Retained pipeline namespace
A pre-existing pipeline namespace keeps step ServiceAccounts and run objects after Helm removal. Set
`pipeline_namespace` to the reviewed name; remove only by these labels, never by name patterns:
```sh
instance="workflows.argoproj.io/controller-instanceid=$namespace"
kubectl --context "$context" -n "$pipeline_namespace" delete cronworkflows.argoproj.io \
  -l "app.kubernetes.io/managed-by=oberth,$instance"
kubectl --context "$context" -n "$pipeline_namespace" delete workflows.argoproj.io \
  -l "oberth.ci/engine=argo,$instance"
kubectl --context "$context" -n "$pipeline_namespace" delete serviceaccounts \
  -l app.kubernetes.io/managed-by=oberth
```
Selectors keep other runs; Workflow deletion removes dependent Pods. Keep the pipeline namespace.
### Local profile
After preserving its recovery material and archives, remove the local profile using its path:
```sh
rm -r -- /absolute/path/to/installation-profile
```
This removes credentials, recovery material, records and backups. Select a live `OBERTH_PROFILE`.
## Command counts
Counts include the [first green build](../README.md#first-green-build), refused registration and
verified retry; a required environment variable adds one flag.

| First green path | Commands | Flags |
| --- | --- | --- |
| Terminal, default ports: install with `--context` | 8 | 3 |
| Unattended, mapped ports: apply only, with `--yes --url --ssh-port` | 8 | 6 |
| Agent, mapped ports: address and SSH port on both commands | 9 | 10 |

`repo add` reads the Oberth server's SSH keys from the profile; the forge pin is server-owned. A dry
run adds one command and its flags, included in the agent row. The three release commands assume no
refusals; missing grants add approval commands and another attempt. `secret put` takes three flags.
