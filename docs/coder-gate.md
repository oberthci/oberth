# Coder gate
Run `bash hack/rw-gate.sh <worktree> <base-sha>` on committed changes.
Use `--dry-run` to print commands without running checks or creating caches.
Changed Go packages run with `-race -count=1`; hold changes add all four packages.
Removed literals also select packages with matching tests; deleted packages are omitted.
Lint, byte budgets, agent guidance, docs, remedies, parity and commit attribution are checked.
Each step reports its result and elapsed seconds; each run keeps logs in `.cache`.
Private scratch/lint caches use `.cache`; GOFLAGS is set to `-p=2 -buildvcs=false`.
`make rw-gate BASE=<base-sha>` runs the same gate in the current worktree.
Check reports with `bash hack/report-check.sh <report>`, or:
`make report-check REPORT=<report>`.
Use FIX.md sections COMMITS, BLAST RADIUS, CONTROLS, TRIZ and GATES; include VERDICT and HEAD.
Paste the gate metadata, step results and RESULT: PASS from one completed run for HEAD.
