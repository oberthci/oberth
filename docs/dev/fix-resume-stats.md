# Fix-resume statistics

Read fix-resume totals with `run_hold_stats` or `GET /api/runs/hold-stats`.
Set `view` to `full` for `repositories`, `repaired_runs`, the per-agent
`totals.agents`, the text of each `other` release reason and the metric
`definitions`; the Status page and `oberth run hold stats` request it.
The default window is 24 hours. Use `since` with `7d`, `30d`, an RFC3339 time or `from/to`,
and `until` for an exclusive RFC3339 end with a non-slash `since`.
Every window counts runs by start, falling back to creation for runs that
never started. The answer gives both the number of runs in the window and
the number with assistance enabled or used. The end defaults to the server
clock. Use `id` to select one run's totals. Without `since`, its window starts
at that run's start (or creation) and includes later runs on its line for
history. Use `run` for a one-run read from its start to now; it replaces
`since` and cannot be combined with `until` or `id`. Repository access applies
to the whole read. **Partial** means the server reached its evidence budget.

- **Offered, opened, repair tried** count recorded hold generations. Opening
  begins with a claim, look, exec or resume. The wide repair count includes
  exec, patch or resume. A command that only reads logs can count as an exec.
  The narrower patch-or-resume count includes bound refusals.
- **Resumed and passed** count cycles. Resumed means the server recorded
  acceptance. Passed means the step passed after that resume. Passes are
  split by patch digest into a new patch, an earlier patch, and no patch.
- **Resume verdicts** count runs once by final verdict. Cancelled or
  unfinished runs are in the unknown verdict count. Agent rows credit recorded
  actions to the supplied label within its authenticated identity. Accepted
  resumes and their outcomes credit the agent that resumed the cycle.
- **Hold to resume** starts at the recorded hold time. Missing timestamps
  are counted separately. **Minutes not repeated** use the largest observed
  elapsed time before a passing hold per run. Each such run still needs a
  clean run.
- **Rebuilds avoided** are unknown. For each run with a passing resume the
  server reports whether the next completed unassisted run on its line passed,
  when that run is present in the selected window.
- **Red to green** starts on the first failed or held run on a line and ends
  at the next unassisted pass without a hold. A line is a branch in a repository.
  Trial and landing branches with the same landing number form one line.
  Use the hold start, then a delivery or claim time, then the red run's end
  when that is all the record contains. Closed episodes give elapsed minutes
  and a median with and without a passing resume. Open episodes have no duration.

Deliberate failures can be marked with `planted:true` on `run_hold_claim`
(`--planted` in the CLI). Query with `exclude_planted:true` to remove those
generations. Other holds in the same run still count.

Hold actions retain timestamps, the caller's label and MCP client name when
supplied. Delivery records distinguish wait replies, event notices, and channel
push receipts. The server records when it writes a response, and the channel
bridge acknowledges a journal event after writing it to its host. The record
cannot establish that a person or agent read the message.

A release recorded with category `needs-design` has cause **released: needs
design**. Category `outside-container` means **released: cannot be fixed in a
hold** and category `refused` means **refused**. The server also reports
**fixed by patch**, **expired unclaimed**, **expired claimed**, **run cancelled**
and **hold lost** from cycle evidence. A hold that Kubernetes shows as lost has the
outcome **failed** and names why, for example **hold lost: out of memory**. An unchanged
passing resume marked `flake:true` records **flake resumed**. Missing causes are **unknown**.
