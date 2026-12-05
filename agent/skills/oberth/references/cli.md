# CI without MCP Tasks

Use the verified absolute CLI and joined uplink profile from the setup skill. No host configuration
or repository checkout of Oberth is needed. Reuse consent for the same concrete action.
If the host cannot load the server skill or says "Observation Tasks are required.", use this path.
Keep `oberth run wait <run>` active in a background shell; use `oberth log <run>` for live logs.
Waits block on observations. Do not replace them with repeated run snapshots. A timeout ends only
the wait; read the state and wait again if unfinished. Exit 1 includes failed/cancelled runs.

Request live assistance only when you intend to fix a held failure:
`git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 -o oberth.assist=1`.
Without oberth.run the push is parked. Use the exact run ID from the receipt.
Keep finished observation independent; also use `oberth run wait <run> --until held` for holds.
Read `oberth run hold list <run>` for actionable, detail and remedy; blocked holds may stay visible.
Wait-until-held requires resume readiness. Held cells can resume while siblings run; follow each
current refusal and remedy. Use the step name exactly as listed, never a template.
Read the original failure with `oberth log <run> <step> --pattern <pattern>` before inspection.
Default offers permit the pusher or an administrator; accept ownership refusals and their remedy.
Review the current step, argv and timeout:
`oberth run hold exec --id <run> --step <step> --argv '["pwd"]'`.
Exec has no stdin; use an explicit shell argv for redirection. Source files are read-only: write a
sibling temporary file, then mv it over the source. Never change mount permissions or replay an
uncertain exec. Commands use the step's identity and mounts and can change downstream outputs.
Exec exits 0 for confirmed success and 1 otherwise; a lost reply means unknown. Never replay it.
Never print secrets, credential files or the environment; accept all assistance refusals.
Explicitly rerun the saved authored command:
`oberth run resume <run> --step <step> --pod-uid <pod> --hold-generation <generation>`.
Use a fresh hold list after each rerun; take pod_uid and hold_generation from the same listed hold.
A failure holds again; inspect, fix and explicitly resume in the same run and Pod.
Never commit or push between live fixes.
Capture and resume stop every process in the held container, including open exec sessions.
Capture and resume restore the delivered git index; other .git changes make resume refuse.
They also remove any stale .git/index.lock.
Check exit_code: CLI exit 1 means inspection failed/refused. A zero inspection exit never resumes
the original command or proves its fix; explicitly resume and observe its result. Missing original
command exit metadata is unknown. Do not abandon before resuming; release ends assistance.
Release holds you will not fix with `oberth run hold release <run> --step <step>`; it never reruns.
Idle holds occupy their Pod and run capacity until TTL expiry. Explicit
-o oberth.assist=1 uses assist.ttl_seconds (default 1200 seconds); default offers use
assist.default_ttl_seconds (shipped as 1200 seconds). Read the hold list for remaining time
and expiry.
Pending or running siblings permit live resume; pre-patch checkouts are qualified if they pass.
Both offer types pause idle TTL during sibling activity, capped at four hours from first failure.
Native deadlines allow arming. Holds need one second plus the observed command duration remaining.
Lists cap remaining time by the earliest native deadline; short budgets refuse with
"native deadline too soon". Accepted reruns finish under native deadlines; failures after expiry
end assistance.
Final native receipts must still settle. Resume explicitly; fixes and restarts never renew
TTL or the cap. Resolve uncertain resume replies by generation and receipt.

At the last hold before final resume, preserve the complete `oberth run patch <run> --json`.
Select a hold with `oberth run patch <run> --step <step> --json` if several exist. Continue with
`oberth run patch <run> --sha256 <digest> --byte-offset <next> --json` using the same step.
Sealed patches survive restart until collection/native loss. Keep a local copy. Compare its
sha256 with patch_digest from `oberth run get <run> --json`; apply and verify at base_commit.
Never mix digests or partial patches; stop on refusal. Review the complete patch before ONE fix
commit; push fresh CI with assist omitted/false.
Revert binary changes before release. Assisted or resumed runs never promote. Assist opt-in alone
with all steps passing and no interventions stays ordinary evidence; zero assist_count alone is
insufficient. Uplink promotion requires uplinks_may_promote: true in default-branch
.oberth/promotion.yaml. Ask an administrator to promote the refused commit or enable that policy.
Use the printed command; never bypass policy. A pass alone is not delivery; confirm publication.
Explicit -o oberth.assist=1 keeps the full hold TTL. Never rely on zero assist_count alone as
evidence proof: with no interventions the run stays evidence; read the promotion verdict.

Group work with `oberth issue create <title> <body> --kind milestone --upstream <name>`.
Global upstream requires an unscoped admin; milestones span an upstream's repositories.
Manual issues can use `oberth issue create <title> <body> --repo <repo>`.
Assign with `oberth issue update <id> --milestone <parent>`; zero clears the link.
Nest milestones one level; close open children first.
Milestone dates: `oberth issue update <id> --due YYYY-MM-DD`; an empty string clears due.
`oberth issue update <id> --labels '["verified in walk"]'` sets labels; an empty array clears.
Create accepts labels too; each edit replaces the whole list.
Six labels, 20 characters each: letters, digits, spaces, dots, hyphens and colons;
normalized lower-case and deduplicated.
List with `oberth issue list --milestone <id> --label <text>`;
this includes issues in child milestones.
Use `oberth issue list --kind milestone` to list milestones. Open issues require an open milestone.
`oberth issue update <id> --expected-revision <revision>` guards edits; reread after a conflict.

For issue work: `oberth issue lock <id>`, then `oberth issue get <id>` for its revision.
Set branch before pushing:
`oberth issue update <id> --repo <repo> --branch <branch> --expected-revision <rev>`.
Push CI; use the fix/resume flow above if needed.
Promote the exact unassisted pass with `oberth promote <sha> --repo <repo>`; follow its receipt with
`oberth promote status <id>` and `oberth publication list --repo <repo>` until delivered.
Read `oberth issue get <id>` for landed, release the tested resulting default commit with
`oberth release <version>`. Observe run and publication, then read the issue for released.
Finish with `oberth issue close <id>`. Landed/released are observed, never authored work statuses.
`oberth issue list --workspace --json` includes milestone progress, unassigned counts and presence;
`oberth issue list --workspace --workspace-milestone <id>` reads one milestone.
`oberth issue list --unassigned` selects ungrouped work.
Unknown delivery and null counts require another read; follow refusal detail's next call.
Use `oberth issue get <id> --activity 6h` for recent activity. Milestones group work; labels are per
occasion. Claim identity is supplied locally by CLI/bridge; display fields grant no authority.
