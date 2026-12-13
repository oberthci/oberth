# FIX: implement one change
Input: issue/base/branch/requirements. Output: commits/report.
## Start
1. Create worktree and branch at the exact public base:
   `git -C <repo> worktree add <worktree> -b <branch> <base-sha>`.
   Missing base: report BLOCKED; never substitute.
   Authorized lane: park `fix/<id>-slug` at the base before editing; require its claim receipt, then read `issue_get`.
2. Build only the requested change. Put other work under OPEN POINTS.
3. Follow [product rules](../../AGENTS.md); security stays at the boundary in one layer.
## Change
4. Trace producers/callers, queries, flags, adapter I/O, enrollment and fixtures.
   Pin detail/filter variants, real JSON/MCP producers and adapter failures; share scoped rules. Control real-adapter commands and over-capacity caches.
   Freeze executable reachable inventories; default inspections stay unarmed without a locator. Reset preflight pins sealed definitions absent from native caches.
5. Test regressions first: fail now, pass on release; check UI shadow boxes with `header-labels.mjs`.
   Restore untouched released paths; inspect `git diff <tag> -- <files>`.
6. Pin durable input recovery, page order/presence. Behavior changes need real-producer deciding tests and removal controls: undo, fail, restore. Persisted encodings need release fixtures; replay older seals after sibling advances, pruned before/after writer upgrades.
   Observer tests pin armed live-to-terminal lifecycles, failures, saved late evidence and same-node retry history before consumer recreation via real store/service.
   UI fixtures in `hack/ui-check.sh`: edges/interiors, classic gutters, fonts, helper-first containers, long pods. Pin labels per read, header spare/tracking, overflow (`page-overflow.mjs`), word breaks (`header-labels.mjs`) and same-branch ages (`scoped-run-rows.mjs`).
7. Changed a message? Update old-text tests:
   `git grep -n 'old text' -- '*_test.go'`; run whole packages and TestUICopyCatalogue for client copy; pin field removals with TestAssistStatsRemovedFieldsHaveNoConsumers.
   Parse printed recipes with real parsers, including option dependencies; docs quote error codes.
8. Keep skill/docs budgets and required phrases; run docs tests and budgets.
   AGENTS.md: at most 40 lines; docs/dev Markdown: at most 60 lines, 4500 bytes. No private paths, hosts, accounts or identities.
9. New packages need OWNER, Spec comment and dependencies.json declarations.
10. Timing tests use fake clocks or synctest, never wall-clock windows that flake under CI load. Native I/O uses live clocks after readiness.
11. Put each process lesson in one numbered rule where it happened. Enforce scriptable rules in tooling; name the script.
    Merge/remove old rules; no duplication.
## Gate
Append result/next step after each check/fix round and before handoff; resolve uncertain replies from the issue.
After authorized CI push, `run_wait` on the receipt’s run, read failure logs, repair eligible own holds via loaded `oberth-ci` using existing consent.
12. Run `hack/rw-gate.sh <worktree> <base-sha>` on the committed final tree.
    Whole packages: -race -count=1; lint, guards, docs, parity, guidance, budgets, attribution.
    Use `hack/rw-gate.sh --dry-run <worktree> <base-sha>` to inspect the plan.
    Run lint; inspect every started focused check’s full result before the final gate.
13. Report platform gaps: macOS skips Linux-only tests; landing reruns them on Linux.
14. Use the project commit identity; no AI attribution.
    Set RW_GATE_IDENTITY to that identity for the gate's author and committer check.
## Hygiene
15. No push, remote changes, VMs, clusters or cloud unless explicitly authorized by the brief.
16. Never use recursive force removal; use `find <dir> -depth -delete`. No cd in compound commands.
17. Never print secrets; use hashes. Check unpublished added lines with `hack/guards/run.py`.
18. Choose securely within scope; report why; proceed.
## Report
Report each round with five [REVIEW](REVIEW.md#triz) answers; run `hack/report-check.sh <report>` before READY; write verdict last.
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
