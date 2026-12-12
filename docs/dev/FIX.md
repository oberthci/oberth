# FIX: implement one change
Input: issue, public base commit, branch and specific requirements. Output: commits and a report.
## Start
1. Create your own worktree and branch at the exact public base named in the brief:
   `git -C <repo> worktree add <worktree> -b <branch> <base-sha>`.
   If the base is missing, report BLOCKED; never substitute another commit.
2. Build only the requested change. Put other work under OPEN POINTS.
3. Follow the [product rules](../../AGENTS.md). Security belongs at the boundary, in one layer.
## Change
4. Trace producers/callers, queries, flags, adapter I/O, enrollment and fixtures.
   Pin detail/filter variants, real JSON/MCP producers and adapter failures as unchanged/intended; share scoped rules. Control real-adapter commands and over-capacity caches.
   Freeze native inventories after argument replacement; refuse uncertainty only when they can vary.
   Reset preflight pins sealed definitions absent from native caches.
5. Test regressions first: fail now, pass on release; check UI shadow boxes with `header-labels.mjs`.
   Restore released code for untouched paths; inspect `git diff <tag> -- <files>`; add no logic there.
6. Pin durable input recovery. Behavior changes need real-producer deciding tests and removal controls: undo, fail, restore. Pin page order and presence. Persisted encodings need release fixtures; replay older seals after sibling advances, pruned before/after writer upgrades.
   Observer tests pin armed live-to-terminal lifecycles, failures, saved late evidence and same-node retry history before consumer recreation via real store/service.
   UI fixtures in `hack/ui-check.sh`: edges/interiors, classic gutters, fonts, helper-first containers, long pods. Pin labels per read, header spare/tracking, overflow (`page-overflow.mjs`), word breaks (`header-labels.mjs`) and same-branch ages (`scoped-run-rows.mjs`).
7. Changed a message? Find and update tests asserting the old text:
   `git grep -n 'old text' -- '*_test.go'`; run whole packages and TestUICopyCatalogue for client copy; pin field removals with TestAssistStatsRemovedFieldsHaveNoConsumers.
   Parse printed recipes with real parsers, including option dependencies; docs quote error codes.
8. Keep skill/docs byte and line budgets and phrases required by tests; run docs tests and budgets.
   AGENTS.md is an index of at most 40 lines; each docs/dev Markdown file is at most 60 lines and
   4500 bytes. Keep all development guidance free of private paths, hosts, accounts and identities.
9. A new package includes its OWNER, package Spec comment and dependencies.json guard declarations.
10. Timing tests use fake clocks or synctest, never wall-clock windows that flake under CI load. Real I/O deadlines use advancing wall time.
11. Put each new process lesson in one numbered rule in the playbook where the miss happened.
    If a script can enforce it, put enforcement in tooling and name the script in the playbook.
    Merge old rules to keep the cap; do not repeat rules in briefs or indexes.
## Gate
12. Run `hack/rw-gate.sh <worktree> <base-sha>` on the committed final tree.
    It runs whole packages with -race -count=1, lint, guards, docs, parity, guidance, budgets and
    attribution. Use `hack/rw-gate.sh --dry-run <worktree> <base-sha>` to inspect the plan.
    Run lint and inspect every started focused check's full result before the final gate.
13. Report platform gaps: on macOS, Linux-only tests do not run; landing must rerun them on Linux.
14. Follow the project's commit identity; no AI attribution lines.
    Set RW_GATE_IDENTITY to that identity for the gate's author and committer check.
## Hygiene
15. No push, remote changes, VMs, clusters or cloud unless explicitly authorized by the brief.
16. Never use recursive force removal; use `find <dir> -depth -delete`. No cd in compound commands.
17. Never print keys, tokens or invitation contents; use metadata, a hash or a fingerprint.
18. Make the best secure choice within scope and explain it in the report; do not wait for guidance.
## Report
Write one report per round with the five [REVIEW](REVIEW.md#triz) answers; run `hack/report-check.sh <report>` before READY and write the verdict last.
```text
VERDICT: READY|BLOCKED
HEAD: <full sha> <branch>
## COMMITS
<sha> <subject>, one per line
## BLAST RADIUS
<function> -> <caller>: pinned by <test> | intended (brief item)
## CONTROLS
<change undone> -> <test> fails -> restored
## TRIZ
<one line per question>
## GATES
<gate PASS/FAIL lines and RESULT; extra commands and results; platform gaps>
## OPEN POINTS
<remaining work, or none>
```
