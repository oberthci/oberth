# Client merge trains

Run from a connected checkout with Python 3, Git and `oberth` on PATH.
Fetch main first, run `make setup`, and supply 1–6 full READY commit SHAs:

```sh
git fetch origin main
hack/train/train.sh --bisect SHA1 SHA2 SHA3
hack/train/train.sh --resume 1 --bisect
```

`--main REF` selects a fresh local main ref (default `origin/main`).
`--remote NAME` selects a configured remote (default `oberth`), never a URL.
`--repo NAME` resolves ambiguous repository selection. Saved base, heads,
remote and repository are frozen on resume.
READY is the coordinator's assertion; this tool does not approve branch reviews.

Ancestor heads come first; independent heads retain input order. Changes to
`docs/plans/PARITY.md`, `docs/plans/dispositions.json`, any `schema*` path,
`*.schema.*` or a `migrations` directory each get a train of their own.
Other consecutive heads share a train. All trains use the same main snapshot.
Promote serial trains separately; fetch main before starting a new batch.

Private worktrees leave the caller's checkout untouched. Each merge uses the
plan-witness driver. `hack/plans/merge.py` validates the merged manifest and
regenerates its parity digest before the final tip is recorded.
Trains use `train/N`, `train/N-2`, etc.; bisect children add `-L` or `-R`.
Pushes request `oberth.run=1` and `oberth.assist=0`, with an empty-ref lease.
Existing remote branches are never overwritten.

Green requires complete exact-run evidence, integer `assist_count: 0`, and
`passed` status. Git and Oberth errors stop the train, including on resume.
The tool prints `oberth promote <tip>`. Only `--promote` authorizes promotion,
and only when every initial train passes. Diagnostic trains are never promoted.
Promotion completion is saved; an interrupted promotion requires inspection.

Red prints failing steps across all pages. `--bisect` submits both halves
concurrently, waits with `oberth run wait`, and recursively isolates failed
singletons. It prints culprit SHAs with their local branch names and a clean
subset, whose combined trains are tested again. Failure isolation assumes
deterministic failures: green halves of a red parent are reported as an
unresolved interaction, never as individual culprits or a clean combination.

`.train/N.json` stores tips, run IDs, verdicts and the bisect graph atomically.
Repeating the same base, ordered SHAs, remote addresses and repository reuses its state.
Use `--resume N` after interruptions or wait timeouts; it reuses saved verdicts
and observes existing runs. Private (0600) `.train/*.push.json` receipts store
only run IDs and Git exit codes; raw diagnostics and old push logs are discarded.
Recovery uses those IDs or exact ref/commit matches from `oberth run list`.
Failed or unknown push exits and ambiguous receipts require inspection.
Resume never retries a submission; cached verdicts require complete evidence and unchanged fetch/push addresses.
State without a supported target binding refuses: keep its evidence, make an empty commit, and submit the new SHA. Different heads start a new numbered train without reusing old evidence.
One client runs per checkout. Keep `.train` until coordination is complete.
No daemon, server scheduler, retry policy or server change is involved.

Exit codes: 0 all initial trains passed; 1 red; 2 error/unfinished/uncertain;
130 interrupted. A successful bisect of a red train still exits 1.

```sh
python3 -I -m unittest discover -s hack/train -p 'test_*.py'
```
