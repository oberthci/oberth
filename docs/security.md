# Security boundary
Oberth admits exact workflows and steps. Argo and Kubernetes execute the granted code.

## The six things Oberth protects

1. **Who calls.** Administrators and uplinks authenticate. Each uplink can touch only its
   approved repositories. A public page shell does not make its data public.
2. **What moves the default branch and releases.** An agent promotes an exact tested commit;
   it cannot push the default branch directly. The administrator may move it themselves.
   Releases use the default-branch release pipeline. An assisted run is never promotion evidence.
3. **Who gets credentials.** Administrator grants bind secrets to the exact repo, file and step.
   Branch CI cannot reach release credentials. Paths declared on the Pod grant no access.
4. **What was tested.** The admitted commit and pinned extra sources stay fixed throughout a run.
5. **Oberth's state.** Runs cannot read or change the server database, keys, credentials or other
   repositories' data. Admission refuses node paths, host namespaces, privileged containers,
   server-owned accounts and protected volumes that would cross that boundary.
6. **Oberth's endpoints.** Git, HTTP and tool requests have bounds and checks against path and
   argument injection. Large or malformed requests are refused with a reason and remedy.
## Agent leases
CLI repository and CI commands and Git book and end leases. SIGINT and SIGTERM end command leases
on exit; SIGKILL leaves CLI leases to expire within 15 minutes after their last covered request.
Git leases end when the connection closes. Browsers book only when using an agent uplink.
Help, version, catalogue, local `whoami`, `init`, `validate`, local checks and `join` need no lease.
Neither do `renew`, invite and uplink admin, status, diagnostics, install, upgrade or rollback.
Backup and verify, restore, restore-database, unseal and removal of access, repo keys, upstreams or
workflow capabilities need no lease. Build, publication and backup keep their existing identities.
Background publication audits (prepare after a landing, attempt, bind and settle) have no
request lease: the server completes a durable intent independently of the initiating request.
Their actor remains the intent's author; request-driven records
carry the admitted request's lease id.
## What this does not protect
Pipeline code can use every granted permission, disclose its secrets or attack reachable services.
Branch code can poison a shared cache; use a separate release cache. Source delivery is no sandbox.
An agent's local checkout stays readable after its lease ends. Revocation cannot undo earlier reads.

Pod defaults are on: no privilege escalation, dropped capabilities and RuntimeDefault seccomp.
Internet egress is open; link-local, RFC1918, CGNAT, IPv6 ULA, cluster and node IPs are closed.
Exceptions: DNS UDP/TCP 53, kube API, server Service ports (SSH too), store and run-namespace Pods.
Use `--egress-allow` for JSON CIDR/port/protocol (`TCP` or `UDP`) exceptions, including LAN mirrors.
`--egress-internet=false` limits internet to that list; `--cluster-cidrs` adds hidden ranges.
Install/upgrade review old -> new rules; `--no-egress` removes run egress. Review network changes.
A NetworkPolicy-capable plugin must enforce it. Pod defaults use `--no-pod-defaults`.
Bundled-store ingress allows server/run/labelled backup Pods on TCP 8200; only store peers get 8201.
External stores have no chart policy. Installer unseal/restore/maintenance use API port forwarding.
Install, upgrade and `install --verify` require `pod-security.kubernetes.io/enforce=baseline` or
`restricted` on pipeline namespaces. Review shows kept labels. New servers enforce `restricted`.
## Assisted edits and patch reads
Each patch page, including terminal reads, requires current hold-exec authority for that run;
ordinary readers get metadata, never file lists or patch bytes. Whole-buffer exact run-secret
matching before any page cannot detect every encoded, transformed or undeclared secret.
Bytes stay in server memory/workspaces, never SQL, backups, logs, events or notices.
Collection/restart ends terminal reads. Restart reconstructs only from a verified live held Pod;
missing bytes refuse. Repairs reaching secret routes, held patch-only steps too, need push right on
the run's ref. Follow the [assistance procedure](operations.md#wait-retry-and-assist).
## Keys, recovery and trust
When a release enables assist, the server ServiceAccount can create `pods/exec` only in its pipeline
namespace. RBAC permits exec into any Pod there; held-step identity, eligibility and caller checks
remain server duties. The grant is not an operator setting; install/upgrade review shows it.
The release's single assist gate controls the server grant; disabled releases grant it no exec.
The controller always has pipeline `pods/exec` create for cancellation, deadlines and sidecar stops.
Pipeline accounts have no chart-granted exec permission. Cluster admins may grant broader access.
Keep profile directories mode 0700 and credentials 0600. Use HTTPS, including localhost. The CLI
checks the saved installation's CA, sends credentials only there and refuses redirects. The bridge
reuses that transport without widening host trust. Browser bearers belong to one origin; sign out on
shared machines. Trust fetched executables only after checking signatures and digests with the
pinned key. Follow [key custody](install.md#keep-the-recovery-files),
[secret recovery](install.md#back-up) and [manual unseal](install.md#unseal-after-restart). Never
paste secrets, tokens, invitations, private keys or recovery values into reports/chat.
## Report a boundary failure

Report boundary failures through the repository's private vulnerability reporting. Include the
version and a minimal reproduction; never disclose credentials or exploits publicly.
