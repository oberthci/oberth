# Coder gate

Run `bash hack/rw-gate.sh <worktree> <base-sha>` on committed changes.
Use `--dry-run` to print commands without running checks or creating caches.
The gate tests changed Go packages with race detection and no test filter;
hold-related changes add all four hold packages, and removed string literals
also select packages containing matching tests. Fully deleted packages are omitted.
Lint, byte budgets, agent guidance, documentation, parity and commit attribution
are checked too. Every step reports its result and elapsed seconds.
Each run uses private scratch and lint caches under the worktree's `.cache`;
GOFLAGS is set to `-p=2 -buildvcs=false` so inherited test filters cannot narrow tests.
`make rw-gate BASE=<base-sha>` runs the same gate in the current worktree.
Check a READY report with `bash hack/report-check.sh <report>` or `make report-check REPORT=<report>`.
Use FIX.md sections: COMMITS, BLAST RADIUS, CONTROLS, TRIZ and GATES; include VERDICT and HEAD.
Paste the gate metadata, step results and RESULT: PASS; the checker matches the reported HEAD.
