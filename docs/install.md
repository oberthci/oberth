# Install and maintain
Use the [first-build commands](../README.md#first-green-build) on Kubernetes 1.30 or newer.
The Linux server bundles patched Git. Any custom seccomp allowlist must permit `fdatasync`.
## Obtain the CLI
On macOS or Linux, with Git 2.51 or newer, curl, OpenSSL and a SHA-256 tool, run:
```sh
curl -fsSLO https://raw.githubusercontent.com/oberthci/oberth/main/agent/skills/oberth/fetch-oberth
sh fetch-oberth
export PATH="$HOME/.local/bin:$PATH"
oberth version
```
The HTTPS script verifies [release](https://github.com/oberthci/oberth/releases/download) checksums
with its pinned key, then binary/record digests. Persist PATH in `~/.zprofile` for macOS zsh logins.
## Review and install
`oberth install --context <context>` asks for missing answers/approval; Enter pages a tall review.
Clients must reach `https://<API host>:30443` and SSH 30022. Kubeconfig stays. For unattended use:
```sh
oberth install --context <context> --dry-run
oberth install --context <context> --yes
```
`--yes` skips confirmation; keep choices identical between review and apply, including
`--url <https-url> --ssh-port <port>` for mapped ports. Pod defaults and run egress default on
([boundary flags](security.md#what-this-does-not-protect)). Review names context, cluster UID,
namespaces, version, endpoints, browser origins, run cap, store, policies and files. Images:
`oberth install --dry-run --output json` or `oberth install --dry-run --detail`. UID binds recovery.
CLI verifies signatures/digests; chart includes server/Argo/store. Keep profile, SSH fingerprint,
deploy key and HTTPS CA pin. Check the endpoint: `oberth system status`.
Bearer browser proxies: repeat `--web-url https://web.example` per origin on install/upgrade.
Review shows saved `public.web_urls`; upgrades keep them. Flags replace; `--web-url ''` clears.
Use HTTPS origins with ASCII/punycode hosts, without paths or wildcards.
[Register](../README.md#first-green-build) deploy key and verify forge fingerprint. SSH URLs:
`ssh://<user>@<forge>/<path>/<repo>.git`; `<user>@<forge>:<path>` is in its home, `git@` from root.
The server owns the forge pin; the profile's `SSH trust` file pins the Oberth server's SSH keys
(`--known-hosts` replaces it). Exit 3: the deploy key was rejected; add it, retry. Binds `oberth`.
`--upstream <name>` selects an identity with its settings; otherwise reuse a match or host.
Use the printed path for accounts/releases; [bind](agents.md#install-invite-and-join).
Install/upgrade: `--parallel N|auto` sets the run cap; `auto` uses CPU sizing or a fallback of four.
`--source-concurrent-runs N` (1..100, default 4) sizes sources and agent waits.
Chart: `sourceDelivery.concurrentRuns`; upgrades keep choices; 4 resets. Review shows size changes;
admission is independent. Older charts accept omitted/default sizes; other sizes need support.
Install/upgrade: `--logs-budget-bytes N` sets chart `logs.retention_budget_bytes` (default 2GiB).
Budget: runs/day × bytes/run × days; 2GiB holds 32 runs at the 64MiB cap; 50 runs/day need 3.1GiB.
A*544MiB+budget+2GiB state/evidence+2GiB spools/mirrors/scratch fits `storage.size`; A=3*ceil(N/16).
Add index disk; expand PVCs or lower budget/N. Proofs go last (24h review, 7d promoted); 80% warns.
## Hosts with one disk
Each store commit waits for a disk sync. With build caches, work volumes and container layers on
the same disk (separate PVCs or not), one build of Oberth gave 1,834 writes, average 20.19 ms,
5.83 % over 100 ms, none over 1 s; most slow writes came as build containers ended and the disk
flushed. A lower `--parallel` does not avoid that. Put the server's data volume on another disk:
then two builds (v0.30.76) gave 21,710 writes, average 2.34 ms, 0.07 % over 100 ms, none over 1 s.
## A second installation in the same cluster
Choose another namespace and two node ports; `--pipeline-namespace` selects the run namespace:
```sh
oberth install --context <context> --namespace second \
  --https-node-port 31443 --ssh-node-port 31022 --dry-run
oberth install --context <context> --namespace second \
  --https-node-port 31443 --ssh-node-port 31022 --yes
```
`--url`/`--ssh-port` override API host/ports; review pairs mappings. Busy ports prompt or refuse.
`--profile` overrides `<context>-<namespace>`. Updates rotate admin keys, revoking certificate/push
access. Keep the profile for updates/rollback and while its admin Secret remains. Without a release,
answers replace the record; review shows changes. Pending revisions must match saved answers.
Hand-made namespaces stay outside removal; `default`/`kube-*` are forbidden. Review names owners;
compatible foreign definitions stay. Required schema fields and served/storage versions must match
our pinned controller. Server namespace is the Argo instance ID; default controllers skip it. Ours
watches its pipeline namespace; names include namespaces. Rollback keeps shared definitions.
Install/upgrade: `--assist-default on|off`, `--assist-ttl 30m`, `--assist-default-ttl 30m`.
Review/status show saved choices; omission keeps them. Whole seconds: 1m <= default TTL <= TTL.
Defaults: on/30m/30m in chart `assist`. Off keeps explicit opt-in; holds occupy run slots.
Removing the Argo release keeps them by resource policy; every run object depends on those
definitions. Upgrading with chart defaults replaces the definitions' contents; use versions the
release notes name as compatible. Install and upgrade refuse workflow definitions that would drop
fields this version submits; after their owner upgrades them, run `oberth upgrade --dry-run`.
See [v0.30.89 release notes](releases/v0.30.89.md) for server and client upgrade order.
## Keep the recovery files
Losing `backup.agekey` loses access to the entire encrypted backup, including issues.
Keep a separate [plaintext issue export](issue-import.md) in a private location.
Copy `~/.config/oberth/<profile>/`, archives, `backup.agekey` and `recovery` off-machine privately.
Full backups encrypt five installation Secrets and bundled store data; log bodies/index are omitted.
Keep each backup's matching administrator private file, age identity and recovery material apart.
`OBERTH_PROFILE` or `~/.config/oberth/current` selects; joining keeps it. Missing admin keys refuse.
## Agent plugins
Add the Claude Code skill and run box with `/plugin marketplace add oberthci/oberth`
and `/plugin install oberth@oberthci`. Default: fetcher's `~/.local/bin/oberth`, `OBERTH_PROFILE` or
joined checkout profile. Elsewhere, use join's `agent tools: stdio MCP server "oberth"` line:
```sh
claude plugin configure oberth@oberthci --values-stdin <<'JSON'
{"executable":"/absolute/verified/path/from-join","profile":"uplink-profile-from-join","runs":3}
JSON
```
Options override defaults; blank is unset. A missing profile hides the box. Avoid checkout files.
The box shows up to `runs` (0..10; blank: three). `/oberth-runs [--limit=N]` adds failure reasons.
Claude Code, Codex and Antigravity plugins register no MCP server. Use join's absolute bridge line:
`agy mcp add oberth -- <line>` or `claude mcp add --transport stdio oberth -- <line>`.
Restart and load the server CI skill. Setup includes CLI fallback without MCP Tasks. Update:
`claude plugin marketplace update oberthci`, `claude plugin update oberth@oberthci`, restart. Codex:
`codex plugin marketplace add oberthci/oberth`, then `codex plugin add oberth@oberthci` (skill:
`agent/.codex-plugin/plugin.json`). Register join's bridge line exactly with
`codex mcp add oberth -- <line>` ([setup](agents.md#connect-the-tools)). For the footer, enable
Custom status line in `/experimental`, restart and select Oberth runs in `/statusline`.
## Upgrade
Upgrade carries live holds and reports their count; claims, generations and deadlines stay.
Hold clocks continue during server downtime; deadlines are not extended. Rollback refuses holds.
Server away: about a minute; running and queued work continues. The workflow controller may restart.
New pushes, log follow and commands may wait or fail during that time.
When the review shows a schema change, take a storage-level copy of the data volume before applying.
Review with `oberth upgrade --dry-run`; apply with `oberth upgrade --yes`.
After upgrade, use that release's verified administrator CLI; repoint wrappers. Use signed releases.
Local charts: `oberth install --chart <directory>`. `--version <version>` selects apply.
`--service-port 443` selects in-cluster HTTPS (default 8443).
`--release-dir <directory>` reads signed files or version directories; versions override flat files.
Invalid directories refuse. Same-schema repair needs both releases in their parent. Review preserves
settings and names defaults, schema/revision and Helm edits. JSON keys/images stay; review text and
approval digest include this notice. Install/upgrade replace Helm edits; rollback/repair refuse.
Finish unlabelled Workflows (not adopted); controller restart step failures: `oberth run rerun <id>`
Profile backups use version/UTC time; copy off-machine. Success keeps three; failure keeps recovery.
`--no-backup` opts out. Records bind cluster UID/revisions/versions and backup digest; completion/
rollback audit versions/revision. Missing receipts leave success; use the printed audit command.
If sealed, `oberth unseal`, repeat upgrade. Wait up to 30 min; on timeout, `oberth system status`.
Once ready, `oberth upgrade` completes the record unchanged. For 18→19 use v0.30.19's verified CLI.
Save the automatic database-only archive, `backup.agekey` and `rollback.json` under
`~/.config/oberth/<profile>/`; copy off-machine; recovery: below. Before downgrading, finish/cancel
non-terminal resumed runs; manually remove orphaned Workflows' `oberth.ci/run-record` finalizers.
### v0.30.22 writer policy
External stores: use the configured CA, `secret_store.writer_role` and `secret_store.kv_mount`.
Session needs Check and self-revocation; scope policy writes to `sys/policies/acl/<writer_role>`.
Bundled stores before v0.30.22: install fresh and restore a full backup ([recipe](#back-up)).
GET `/v1/sys/policies/acl/<writer_role>`; compare `data.policy` bytes with `previousWriterPolicy`
in [the exact old policy](../internal/secretstore/external_writer_policy_test.go); use `<kv_mount>`.
Current text needs no update; unknown drift needs review, never this overwrite recipe.
For exact old text only, POST the same URL with JSON field `policy` set to these two lines
(substitute `<kv_mount>`, join with a newline, no trailing newline):
```hcl
path "<kv_mount>/steps/+/*" { capabilities = ["create", "update", "delete", "list"] }
path "auth/token/revoke-self" { capabilities = ["update"] }
```
GET to verify, run Check, then POST `/v1/auth/token/revoke-self` to revoke the session:
`oberth secretstore check --config <config> --ca-file <ca> --token-file <operator-session>`.
## Roll back
For 36→35 restore the pre-upgrade backup on the schema 35 server. All post-upgrade writes are lost.
Live holds refuse; server away about a minute. Unreadable holds are reported; rollback continues.
Rollback to v0.30.51+ keeps archive finalizers, saving evidence/logs before Pod GC; artifact
locations stay until native Workflow TTL. Without offer support, this release's unopened holds
have only the 4h or earlier native cap. Review `oberth rollback --dry-run`; apply with `--yes` and
original profile. Schema/cluster UID/revision mismatches refuse writes. Reruns resume; no record:
inspect revision. Offline, `--release-dir` needs signed source-version files; other versions refuse.
An edit by an older binary drops labels, milestone and lock display from that issue.
For database-only archives, verify the digest, decrypt privately and pipe to the source-version
`oberth restore-database --destination /restore/oberth.db --schema-identity oberth-schema-v1
--audit-domain oberth-audit-v2`. Keep original Secrets/store/chart choices; run its verified
server/chart. Unlike restore below, archives exclude Secrets, store data and logs. All post-backup
runs, evidence, timing receipts and audit entries are lost. Newer archives cannot recover older
servers. Never lower schema numbers or drop tables to downgrade.
Database recovery accepts schemas 22, 23 and 24. Older archives receive
“Backup schema 18 is too old. Restore with its release, upgrade via v0.30.58 to this one.”
Use the backup's source release on an empty volume, then upgrade the recovered installation
via v0.30.58 to this release; verify a fresh backup before discarding the original.
For same-schema rollback, pause schedules and finish/cancel every child;
verify collection before removing YAML declarations, then recreate schedules before resuming them.
## Back up
[Portable copy](releases/v0.30.88.md#portable-recovery) with `oberth backup --password-from-stdin`.
Only `oberth backup --export-issues` also writes [plaintext issue files](issue-import.md).
This includes history in the backup. Use `--print-schedule --export-issues` to opt in for Jobs.
Protect the volume and rotate the plaintext files separately. The backup key cannot be recovered.
`oberth backup --out <new-archive-file>` encrypts state, bundled store data and five installation
Secrets: CA key, forge deploy key, SSH host key, store TLS and administrator public login keys.
`oberth-backup-signing`: age recipient; signs `<archive>.manifest.json`; checks data; SHA256 apart.
Keep `installation.json.backup_public_key`; ConfigMap drift refuses. Copy both off-host unrenamed.
Backup/upgrade/offline/Jobs default: essentials; `--with-history` adds run history. Scope is shown.
Essential: issues/server state, audit seam; no runs/publications/in-flight work. Forge guards tags.
`--dry-run` previews. Hard links, no overwrite. Database-only/pre-upgrade omit store/Secrets.
Install/upgrade `--max-database-bytes N` saves 1 GiB default/4 GiB max; zero keeps it.
`oberth system status`: bound; backup overrides once; `--detail`: Helm revision; upgrade reapplies.
`oberth restore --from <archive> --identity-file <private-age-file> --dry-run` reviews offline.
`oberth backup verify` uses these inputs: `--backup-profile <name>` or `--sha256 <saved-digest>`.
Restore with the same or a newer release. v0.30.17 cannot read archives with forge host pins;
v0.30.18 cannot verify v0.30.19 signed manifests. Keep a verified v0.30.19+ CLI or saved SHA256.
Keep age, administrator and unseal files apart: the archive has neither age identity nor unseal
material. Database-only backups cannot restore store values; keep originals to put again.
`oberth access list --repo <repo> --kind store_path --json` lists paths/steps, never values.
`--output json` warnings exit 0: optional `warning` has `code`, `reason`, `remedy`, optional `id`,
`context`, `detail`; also on standard error; clean and dry-run results omit `warning`.
`oberth backup --directory <dir> --keep 7` prunes signed verified full copies on success (1–1000);
`--database-only` refuses `--keep`. Signed `manifest.installation_id` is the signing public key.
Foreign copies need `--allow-shared-directory`; other names/links/unsigned copies stay.
Before upgrade, reapply schedules with this client’s `backup --print-schedule`; finish old Jobs.
`oberth backup --print-schedule` prints [CronJob and scoped RBAC](backup-schedule.yaml). Edit image,
PVC/schedule; apply in the Restricted server namespace. No profile/kubeconfig/decryption key is
mounted. The Job retries 503s six times (1–16s waits), with two Pod retries. `oberth system status`
shows jobs/missed runs/last success. Bootstrap grants snapshot access; legacy stores need a store
admin (`--token-file`). Rollback keeps `oberth-backup`; schema changes fail Jobs until upgrade.
For saved shares, set `disable_unauthed_generate_root_endpoints=false` only briefly: restart/unseal,
run setup below, restore `true`, then restart/unseal again (OpenBao guidance, native API below):
`oberth secretstore setup --backup-only --config <config> --ca-file <ca> --unseal-file <share>` OTP
stays in memory. Public `<share>.backup-setup.json` records store/nonce before root generation. Keep
the share at `~/.config/oberth/<profile>/recovery` in a writable persistent directory. Setup checks
backup receipts beside it and `<config>.backup-setup.json`; config/CA may be elsewhere.
Rejected or unfinished attempts need cancellation only. Uncertain replies block setup.
Revocation removes the receipt. `DELETE sys/generate-root/attempt` cancels unfinished generation
only. For uncertain issuance, obtain a separate native quorum session; keep OTP/reply private.
`LIST auth/token/accessors`; `POST auth/token/lookup-accessor` for each `accessor`; coordinate with
root owners. `POST auth/token/revoke-accessor` for other root-policy accessors; revoke cleanup last
(`POST auth/token/revoke-self`); remove receipt/retry. Lost replies/accessors lack nonce recovery.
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
Keep hooks enabled: Helm pre-delete releases archive finalizers. Copy logs first. Helm
removes server/controller/store/permissions/policies and its pipeline namespace; existing ones stay.
These remain in the server namespace; Helm never owned the five Secrets:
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

Cluster-wide PriorityClasses `oberth-run-<namespace>-<tier>` stay too: by default tiers `lint`,
`qualification`, `promotion` and `release`. Delete them by exact name.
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
`$pipeline_namespace` to the reviewed name; remove only by these labels, never by name patterns:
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
Joined uplink profiles are separate directories; remove this installation's the same way. Delete the
link `~/.config/oberth/current` if it names a removed profile. Each checkout keeps its Git remote
`oberth` and local `[oberth]` section: run `git remote remove oberth` and
`git config --local --remove-section oberth` there. The forge keeps deploy keys: delete them there.
## Command counts
After CLI setup, registration refusal/retry included (commands/flags): terminal `--context` 8/3;
unattended mapped `--yes --url --ssh-port` 8/6; agent mapped (address and SSH port twice) 9/10.
Agents add dry-run; env adds a flag. Release: 3 + grants/approval/retries. `secret put`: 3 flags.
