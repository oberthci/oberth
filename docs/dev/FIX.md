# FIX: implement one change
Input: issue, public base commit, branch and specific requirements. Output: commits and a report.
## Start
1. Create your own worktree and branch at the exact public base named in the brief:
   `git -C <repo> worktree add <worktree> -b <branch> <base-sha>`.
   If the base is missing, report BLOCKED; never substitute another commit.
2. Build only the requested change. Put other work under OPEN POINTS.
3. Follow the [product rules](../../AGENTS.md). Security belongs at the boundary, in one layer.
## Change
4. Trace changed functions, queries, flags, adapter I/O and setup callers, including enrollment.
   Pin detail/filter variants, JSON/MCP producers and adapter failures as unchanged or intended; share rules preserving scope. Count upstream commands through real adapters and fill caches past capacity; prove both by removal controls.
   Reset preflight must pin sealed definitions absent from native caches.
5. For a regression, write the pinning test first: it must fail now and pass on the release tag.
   Restore released code for untouched paths; inspect `git diff <tag> -- <files>`; add no logic there.
6. Pin supplied inputs through durable recovery. Every behavior change needs a deciding test and a removal control: undo it, show failure, restore. Pin page order as well as presence. Persisted encodings need a released-format fixture; replay older seals after sibling advances, pruned before and after writer upgrades.
   Observer fixes pin armed live-to-terminal lifecycles and failures before consumer recreation through real store/service tests.
   For UI rows, use production-shaped fixtures and `hack/ui-check.sh`: edges, classic gutters and fonts. Pin release labels per read, scrollers with `page-overflow.mjs`, word breaks with `header-labels.mjs` and same-branch ages with `scoped-run-rows.mjs`.
7. Changed a message? Find and update tests asserting the old text:
   `git grep -n 'old text' -- '*_test.go'`. Run those whole packages too.
   Validate printed recipes with their real parsers, including option dependencies. In docs, show an error code only inside a quoted message.
8. Keep skill/docs byte and line budgets and phrases required by tests; run docs tests and budgets.
   AGENTS.md is an index of at most 40 lines; each docs/dev Markdown file is at most 60 lines and
   4500 bytes. Keep all development guidance free of private paths, hosts, accounts and identities.
9. A new package includes its OWNER, package Spec comment and dependencies.json guard declarations.
10. Timing tests use fake clocks or synctest, never wall-clock windows that flake under CI load. Real I/O deadlines use advancing wall time.
11. Put each new process lesson in one numbered rule in the playbook where the miss happened.
    If a script can enforce it, put enforcement in tooling and name the script in the playbook.
    Merge or remove an old rule to keep the size cap; do not duplicate rules in briefs or indexes.
## Gate
12. Run `hack/rw-gate.sh <worktree> <base-sha>` on the committed final tree.
    It runs whole packages with -race -count=1, lint, guards, docs, parity, guidance, budgets and
    attribution. Use `hack/rw-gate.sh --dry-run <worktree> <base-sha>` to inspect the plan.
    A test-name subset helps iteration but never counts as the final gate.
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
