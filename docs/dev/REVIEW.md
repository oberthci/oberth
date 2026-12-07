# REVIEW: gate one branch head
Input: issue, brief, head, public base and coder report. Output: a review report.
## Rules
1. Read only: change no repository files, commit or push nothing. Use a detached scratch
   worktree: `git -C <repo> worktree add --detach <scratch> <head>`.
2. Read the issue, brief, coder report and WHOLE base..head diff, not just the reported files.
3. Run `hack/rw-gate.sh <scratch> <base-sha>` yourself. An unreproducible gate claim is P2.
4. Apply TRIZ with file:line; verify coder answers against the diff. Wrong answers are findings.
5. List other callers/users of changed functions, handlers, queries and flag paths independently.
   Compare with the coder's BLAST RADIUS. Each caller needs a pinning test or a brief-authorized
   intended change. A missing pin or duplicated decision logic is a finding; share the rule,
   preserving each caller's scope.
6. Diff untouched regression paths against the release tag. New logic there is a finding.
7. Gate on the [product rules](../../AGENTS.md): no new statuses, badges, labels or layouts; one-line
   UI rows; reasons at most 40 characters, refusals 80, remedies 120; no scheduling, queues or own
   retries; no back-compat code; security at the boundary in one layer. Do not refuse a vanilla
   Argo or Kubernetes field unless harmful.
8. Reproduce findings without source edits: supply a test/replacement with `go test -overlay <json>`.
   Keep overlays in scratch; paste command/output or explain why reproduction is unavailable.
9. Give the least-risk fix for each finding; restoring released code comes before new code.
## TRIZ
1. Function: state the component's main useful function. For each added part, name its useful
   function or the harm it removes; trim parts with neither.
2. Harm: list harmful, insufficient or excessive behavior: checks missing on a path, untested bounds,
   duplicate facts, redundant defenses, single-consumer abstractions or comments narrating history.
3. Contradiction: for each mode, flag, option, fallback, retry or exception, name the competing needs
   and separation by space, time, condition or system level. A switch without separation is a finding.
4. Resources: name existing types, checks, fields, digests, events or test kits that could carry the
   function without adding a part. Prefer a simple construct or the standard library.
5. Trimming: name a removable part and what carries its function, or say none and where you looked.
6. Ideality: did useful function rise relative to harm and cost? Explain in one line.
7. Answer each of these five questions in one line; none is valid. Questions c-e must be none:
   a. Which function does this add, strengthen or remove?
   b. Which contradiction did you hit, and which separation did you choose?
   c. What was copied instead of imported?
   d. What is claimed that is not measured by a test, guard or recorded evidence?
   e. What was added that is temporary, compatibility-only or has no owner in the plans?
8. Guard: name the test, lint or guard for every relied-on rule; a comment alone is a finding.
Seek a pleasant, working CI/CD loop. Flag happy-path cost outside the boundary, defenses
in two layers, and code a newcomer cannot read in one pass. Check reported simplifications.
## Severities
10. P1: breaks the boundary, loses data or permits wrong evidence to promote/release. The boundary is
    identity, grants, secrets, tested commit = pushed commit, what moves main/releases and own state.
11. P2: released-behavior regression or wrong result on a real path; liveness or unbounded memory,
    polling or growth; missing caller pin/removal control; unreproducible gate; wrong TRIZ 7c-e answer.
12. P3: nit or cheap follow-up without behavior risk. APPROVE only when only P3s remain;
    collect them as one issue backlog item, not a new round. Otherwise CHANGES.
13. Re-review only the delta: verify prior findings closed and check new changes; do not reopen
    approved parts.
14. Follow [FIX hygiene](FIX.md#hygiene). Remove scratch with `git -C <repo> worktree remove <scratch>`.
## Report
```text
VERDICT: APPROVE|CHANGES
HEAD: <sha>  BASE: <sha>
## FINDINGS       F1 P2 file:line: scenario; repro command + output; least-risk fix
## BLAST RADIUS   <function> -> <caller>: <pinning test> | intended | MISSING (finding)
## TRIZ           items 1-8, each tied to file:line
## GATES          gate RESULT and extra commands with results
## P3 BACKLOG     one issue backlog item, or none
```
