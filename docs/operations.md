# Operate Oberth
`oberth system status`: readiness; `oberth commit status <ref>`: CI. After replacing the signing
key, run upgrades with the new release's client; an older client pins the earlier key and refuses
the new release. [Installation](install.md) covers upgrades, backups and unseal. Before rollback
below v0.30.28 revoke all release delegations; a dead server takes
`--force-downgrade-without-grant-check`. Repeated not ready results never authorize an upgrade,
rollback or restart. Inspect the reported component and remedy; keep observing runs in flight.
Maintenance needs explicit authorization for its target and changes after reviewing active runs. For
k3s >=1.32 host changes, follow the [single-node
recipe](../hack/capacity/README.md#s1a-host-profile) and its exact native drop-in.
## Read a failure
```sh
oberth run list
oberth run get <run>
oberth log <run> <step>
```
Copy push/list IDs; use unique hex prefixes of at least eight characters, or full scheduled IDs.
Runs show trigger, schedule, rerun source, actor and assist use. Read the reason, then Detail
for Pod name, full message and exit code. Show text whole: status reasons fit 40 characters; refusal
reasons fit 80 and remedies 120. Steps follow dependency levels ([pending
steps](pipelines.md#plans-and-budgets)); web rails and CLI/agent `┌│└` marks enclose parallel groups
with visible ends. Missing duration is unknown. See step, attempt or container logs; page incomplete
windows and earlier output. The `secret` tag marks credential intent, not that a value was read.
Runs may be Argo-queued, waiting for a node, running, passed, failed or cancelled. Holds show live
eligible containers. Backfill keeps history; failed archives log a reason and back off to an hour.
Finish removes owned Pods after log handoff. Unfinished Pods are stopped first; unscheduled,
unstarted Pods get never-ran receipts. Archive guards give up after 24 hours of failed collection.
Workflow TTL: 300 seconds after success, 24 hours after failure. Eligible finished log bodies
are evicted above the 2 GiB budget; indexes and trim receipts remain. See [retention settings](
install.md#review-and-install) and [Workflow TTL settings](../charts/oberth/values.yaml).
All bodies count; protected ones stay. Timing expires 30 days after finish during daily maintenance.
Passing and publication are separate; check publication if a tag has not reached the forge.
## Wait, retry and assist
```sh
oberth run wait <run>
oberth run rerun <run>
```
`--timeout-s` spans 600s waits; CLI adds 30s for summary. MCP callers call again. Timeout leaves
work running: exit 0; failed/cancelled/refused: 1. Caller interruption wins. Reruns create runs;
moved refs may need push. Admins rerun releases. [Retry](agents.md). Exec/patch failure, refusal or
unavailability: exit 1. Default hold: 1200s; slot frees; pusher/admin. Hold logs: `oberth-hold:
command exited N`, idle UTC deadline and release guidance. `##### Oberth assist cycle` and `resuming
step` mark fix summaries. `- failed: exit N`: recorded failed-command code; `unknown (exit code not
recorded)`: no resume audit record. Opt out: -o oberth.assist=0. `oberth run hold list <run>`: exact
steps/eligibility. `run wait --until held`: actionable. Sources read-only: write a sibling temporary
file; mv. Release: `oberth run hold release <run> --step <step>`. Idle holds use Pod/run capacity
until TTL. Pauses end 4h after first failure. Reruns finish under native deadlines; post-expiry
failures end assistance. Lists cap TTL by native time. Deadlines allow arming; holds may refuse with
`native deadline too soon`. Outside templates, use sealed `{{workflow.parameters.x}}`. With consent,
fix in the held step with `run hold exec`; run_resume reruns current hold_generation; repeat in the
same run and Pod while siblings run. Never commit or push between live fixes. At the last hold
before final resume, save the complete combined patch with run_patch. Check sha256 against the final
run_get patch_digest; apply and verify at base_commit C. Show the complete patch to the person for
review before committing. Make ONE fix commit; push with -o oberth.run=1 for fresh unassisted RF. A
green run with assist available but unused promotes directly. Sealed patches survive restart until
collection/native loss. run_get freezes assistance_exclusion cause and step; assisted runs are never
evidence. assist_count counts attempted interventions, including no-exec resume and unknown
dispatch; refusals without rerun dispatch count zero. Revert the binary change before release. Never
print secrets, credential files or the environment during assistance. Passed before patch is stale.
[Fix/resume](../internal/api/skills/oberth-ci/references/fix-resume.md). `oberth run cancel <run>`
stops work. Purge: `oberth run purge --id <run> --what logs --reason <reason>`; reread after lost
replies. Changed artifact inputs refuse resume; stale assisted passes don't predict clean checks.
## Browser access
Keep `public.url` reachable directly with end-to-end mTLS for CLI, MCP and uplinks. For a browser
proxy, set additional `public.web_urls` through [install or upgrade](install.md#review-and-install)
using `--web-url` for bearer sessions only. Extra origins cannot authorize certificate sessions or
enrollment. Match scheme, host and port exactly; suffixes, other ports and HTTP refuse. Requests
without Origin keep existing rules. Open the browser URL or watch link for Runs, Repositories,
Issues and Status. On the direct URL, use a bearer or browser certificate. Create a short-lived
credential outside Git on the admin profile; add `--ssh-public-key` only for Git access.
Choose an unused identity name. Scope accepts upstream names (every repository there) or exact
`upstream/organization/name` repositories. Only `["*"]` lifts the limit; `[]` refuses.
One public PEM CSR: `--csr-file x.csr`/`--csr "$(cat x.csr)"`/`--csr="$(cat x.csr)"`; keep key local
```sh
mkdir -m 700 <private-directory>
oberth uplink add --identity browser-reader --scope '["<upstream>"]' \
  --bearer-file <private-directory>/browser.token --ttl 1h --reason 'Browser access'
```
The command writes a new private bearer file and refuses to overwrite one. Keep it and any private
key out of Git, reports and chat. Transfer the bearer privately to its intended user; paste it only
into this installation's Sign in form, never a URL or command argument. The browser retains it for
this origin and sends it in the authorization header. Sign out afterward; use a trusted browser
profile on shared machines. The public shell has no run data. Reads obey scope; actions also require
suitable state and server authority. The bearer expires in an hour. To end access, revoke it:
```sh
oberth uplink revoke browser-reader --reason 'End browser access'
```
Revocation cannot retract copied data. Issue bodies are plain text. An administrator closes a CI
issue with `oberth issue close <id> --reason '<why>'`. Open issues go stale after 24 hours unchanged
(2 if `active`): `server.runtime.issue_stale_after_seconds`, `issue_active_stale_after_seconds`.
## Grants and secrets
`oberth access list --repo <repo> --kind store_path --json` lists grants and `default_branch_only`;
admins see each account as `present` or `absent`. `--default-branch-only` on `access allow` or
`secret put` needs fresh default-ref proof; other runs withhold credentials and say why. Store and
projected identities use separate default-only principals. Operator pushes must extend the fresh
forge head; schedule children get fresh proof; release workflows refuse the flag. Plain `secret put`
refuses a condition change. Repeat the flag to rotate; change it by revoke, `access allow`, then the
put that approval prints. `oberth access revoke` takes no condition flag and deletes copies.
`Grant revoked; secret still stored.` means repair and repeat; copied data cannot be retracted.
`access dismiss` handles pending requests. Declarations grant nothing; audit records requests.
A `device` grant hands out a device; see [secret writes](pipelines.md#secrets-and-identity).
Approve resource grants with the [recipe](pipelines.md#kubernetes-resources-and-virtual-machines).
Admins delegate: `oberth access allow --kind release-rerun|release-identity --repo <repo> --identity
<uplink>`; list/revoke same tuple (live scope). Only exact repositories are supported;
upstream-scoped delegations are unavailable. Latest failed release only; non-infra failures get one
delegated rerun per tag (admin ones don't count). Exact plans and complete receipts (all retries)
must prove no run of its ref reached publish/credentials. Unknown proof refuses.
Identity confirms a pending recipe's exact file/step/audience before any publish or identity grant.
Revoked grants block. `delegation.used` audits grant, target, outcome, failed steps; error refuses.
Live pins: `oberth access allow --kind source-pin <consumer> <producer>`; no drain or key rotation.
Revoke: `oberth access revoke <consumer> --kind source-pin --producer <producer>`; audited.
Decisions: `oberth access list --kind source-pin --revoked`. Revocations override installer pins.
Install/upgrade: `--source-pin C=P`, `--no-source-pins`; `--detail` counts effective pairs.
Full backups encrypt store data and installation Secrets; database-only excludes both. Keep
originals: `recovery` unseals, but cannot restore. See [backup and recovery](install.md#back-up).
Install configures the bundled store; external checks need an operator Pod on the store network:
```sh
oberth secretstore check --config <server-config> \
  --ca-file <store-ca-file> --token-file <operator-token-file>
oberth secretstore setup --config <server-config> \
  --ca-file <store-ca-file> --token-file <operator-token-file>
```
Supply `--config` (reachable server store address/audience), `--ca-file` (CA), and `--token-file`
(private OpenBao operator token). The administrator profile lacks them; a projected Kubernetes login
token is not an operator token. Follow [operator inputs](install.md#unseal-after-restart).
`check` reads rules; `setup` writes static roles/policies, only for reviewed repair.
## Schedules and the one run cap
`.oberth/schedule.yaml` on the default branch contains a `schedules` list. Each entry has a unique
`name`, numeric five-field `cron`, optional `branch` and `timezone`, and Argo `concurrencyPolicy`.
UTC is default; named shortcuts and seconds refuse. Each entry selects its branch's build pipeline,
never a release, with a push's grants and its own source as last admitted. A branch on the forge
is found too; push others: `git push oberth <branch>`. Put `{{...}}` only in `spec.templates`;
keep other `spec` fields literal: Pod metadata, arguments, volumes and `templateDefaults`.
A branch cannot contain `{{`. Pushed runs have neither restriction. Preparation refuses before
publishing and names the field. Reason: `schedule field must be literal`:
> Move the expression into a template; schedules need literal spec-level fields.

For a dynamic branch, the reason is `schedule ref contains template syntax`:
> Rename the branch without '{{'.
```sh
oberth schedule list --repo <repo>
oberth schedule pause --repo <repo> --entry <entry>
oberth schedule resume --repo <repo> --entry <entry>
oberth schedule trigger --repo <repo> --entry <entry>
```
Pause stops future admission, not accepted work. `oberth schedule list` shows each entry's
repository, pause state and any refusal. The list does not predict the next occurrence.
Argo fires and handles overlap; Oberth adds no timer. `oberth lock status` shows lock holders.
Set `activeDeadlineSeconds` on scheduled pipelines: a run Oberth never records waits till then.
## Events and cursors
`oberth events wait --after-id <cursor>` observes authorized durable events; `oberth audit` gives
administrator action receipts. Progress observations are not audit records. `--repos`, `--run-ids`,
`--refs-glob` and `--kinds` take JSON arrays, even for one item; `--own` is a boolean. Start at 0:
```sh
oberth events wait --after-id 0 --repos '["<repo>"]' --kinds '["run.updated"]' \
  --refs-glob '["refs/heads/*"]' --json
```
Scope applies before output; a glob's star never crosses a slash. Save the JSON `next_after_id` for
the next `--after-id`, even on an empty page or timeout. Do not derive it from visible events. Drain
more pages before waiting, skip handled IDs, and resume after the saved cursor on reconnect. After a
gap, reread current run/repository state and resume from the returned cursor. `run.updated` asks
observers to reread progress; it authorizes no action. Incomplete history is no permanent snapshot.
## Retention and publication
Ordinary events remain 30 days; progress remains 24 hours or the newest 10,000, whichever removes
first. This changes no terminal, hold or publication retention. Retention and timeouts cancel no
work. Logs default to 64 MiB per run. Purged, cut, running and empty output differ: read reason and
detail. A stream ending does not prove completion. `oberth log <run>` follows output and reports the
observed result; permission refusals keep their remedy. Recheck state after reconnects or removal.
`oberth publication list --repo <repo>` shows deliveries. Pending or failed rows are the publication
outbox, separate from push recovery. `oberth publication retry` requests delivery;
`oberth publication abandon` abandons it. Their help names the required identifier and reason. A
release is published after its admitted tag is delivered with the tested commit and receipt.
## Single-node host recipe
For k3s >=1.32, save prior config, drain naturally and remove conflicting kubelet CLI flags.
The operator writes `90-capacity.conf` under `/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/`:
```yaml
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
maxPods: 110
systemReserved: {cpu: 1500m, memory: 4Gi}
kubeReserved: {}
enforceNodeAllocatable: [pods]
imageGCHighThresholdPercent: 75
imageGCLowThresholdPercent: 65
imageMinimumGCAge: 2m0s
imageMaximumGCAge: 168h0m0s
mergeDefaultEvictionSettings: false
evictionHard:
  memory.available: 1Gi
  nodefs.available: 10%
  nodefs.inodesFree: 5%
  imagefs.available: 10%
  imagefs.inodesFree: 5%
evictionMinimumReclaim:
  nodefs.available: 10%
  imagefs.available: 10%
evictionPressureTransitionPeriod: 5m0s
containerLogMaxSize: 10Mi
containerLogMaxFiles: 5
```
Keep kubeReserved empty: 1500m/4Gi already reserves the combined daemons. Restart k3s only
in that maintenance window; capture effective configz and allocatable, then qualify and uncordon.
Keep containerd's generated config and native GC defaults; review effective values with
`oberth install capacity --output json < evidence.json`. [Full recipe](../hack/capacity/README.md).
[k3s configuration](https://docs.k3s.io/installation/configuration) defines drop-in precedence.
