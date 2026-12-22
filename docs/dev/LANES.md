# Lane CI identity
Each lane host uses its own push-only uplink and the exact repository scope
`[":push","upstream/organization/name"]`. The restriction is not an upstream grant.
It permits Git pushes and repository/run list, get, log, status and wait reads.
It also permits exact issue get/append under the identity’s live claim and hold list/exec,
live resume and patch on its own runs, and `oberth renew` of its current certificate (same key
and scope, at most the recorded lifetime; `oberth mcp` adds a daily line to a tool answer in the
last 7 days). Terminal API retry, hold abandon and other tools refuse.
A fix can still request retry through the push option `oberth.resume=1`.
A held log read is recorded for the run's own pusher. Only claim, exec, patch or resume opens a hold.
Agent default-branch rules remain.

## Operator activation
After the release containing this policy is live, an operator creates one fresh key and
client profile per host, outside Git, and registers its public SSH key and CSR with
`oberth uplink add`, an explicit `--identity`, `--scope '[":push","<upstream>/<org>/<repo>"]'`
and a chosen `--ttl`; omit `--admin` and grant no release or access delegations. Protect
private directories with mode 0700 and private files with 0600. Install only that host's
restricted profile/key in its launcher; keep operator credentials out of lane environments.
Verify scoped CI reads and refused control calls before enabling pushes; revoke/rotate
through the operator profile. No launcher creates grants or falls back to operator access.

## Notes
`issue append` starts each note with `[agent · unverified]` when a label is set and `[identity]` otherwise.
The header omits the host name.

To remove hosts from older notes, an administrator with filesystem access should stop
the server and back up the database.
Preview the affected issue IDs and line numbers using the absolute database path.

```sh
oberth issue migrate-notes --database /data/oberth.db --dry-run
```

Check each line in the issue body, counting from 1. Plain text can look like a note header.
The command preserves registered identities containing `@`. If every match is a header,
replace `--dry-run` with `--apply` to remove the host suffixes and advance each affected
issue's revision once.

## Launcher environment and brief template
Both local and remote launchers export `OBERTH_AGENT` as the selected lane name.
Use 1–24 ASCII characters, starting with a letter or digit. The remaining characters
may be letters, digits, dots, hyphens or underscores. Use the host's restricted profile
for CLI calls and its SSH key for pushes. Set the label on the destination host for a
remote launch. Supply this brief after those credentials are installed:

For an authorized lane task, park `fix/<id>-slug` at the base before editing; require the claim receipt, then read `issue_get` for the task ID.
Append a concise result and next step after each check/fix round and before handoff; resolve uncertain replies from the issue.
After an authorized CI push, follow the receipt’s exact run with `run_wait`, read failure logs and repair eligible own holds via the loaded `oberth-ci` skill using existing consent.
Push each committed fix. Request CI explicitly with `-o oberth.run=1`; an ordinary agent push parks. Read the returned run ID and observe it with `oberth run wait <run>` and
`oberth log <run> <step>`. For a failed run, use the push option named in its advice.
Use `-o oberth.run=1` for the full unassisted evidence run.
Surface refusals for operator action. Keep the host identity and lane label distinct.

## Failed run advice
For a local fix, advice defaults to a full push. It names a resume push for an eligible branch
with passed work only when all failed steps started after the midpoint of the recorded run.
Missing timing calls for a full run. The retry estimate counts steps that never started.
While a late failure is still finishing, read the run again and follow its next line.
When a resume push takes the full-run route, its receipt gives the reason on one line.
