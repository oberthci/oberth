# Fix held steps and review one patch

Held-step assistance is enabled for eligible branch runs by default
under the assist and secret-route guards.
A notice or inspection never starts a rerun.
Reuse consent already given for the same concrete action; obtain missing consent before mutations.
Never print secrets, credential files or the environment during assistance.

## Live held-step loop

Start from pushed C. Assist defaults on for eligible branch runs; -o oberth.assist=0 opts out.
A green run with assist available but unused promotes directly. Read holds with run_hold_list.
For an unmatched step, list holds; use names exactly as listed, never template names or shorthand.
Read actionable,
detail and remedy: a blocked hold can remain visible; wait-until-held requires resume readiness.
Held cells can resume while siblings run; follow each current hold's refusal and remedy.
Read run_logs for that exact held step's original failure before inspection.
Default offers permit the pusher or an administrator; accept ownership refusals and their remedy.
Live holds use current helper receipts; a delayed readiness probe does not hide them.
A failed hold lookup is not an empty list, even when unarmed-step reasons are available.
For pods/exec access refusals, ask the operator to restore access in the run namespace.
After consent, fix in the held step with run_hold_exec. Explicitly rerun its saved authored command:
`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`.
Use a fresh hold list after each rerun; take pod_uid and hold_generation from the same hold.
The run, tested C, native identity and Pod stay the same. A failed rerun holds again at the next
generation: inspect, fix, explicitly resume and repeat. Never commit or push between live fixes.
A commit argument on a live hold refuses. Do not abandon before resuming; abandon ends assistance
without rerunning.
No observer, form, retry advice or successful inspection starts a rerun.
Capture and resume stop every process in the held container, including open exec sessions.
Capture and resume restore the delivered git index; other .git changes make resume refuse.
They also remove any stale .git/index.lock.

A source patch invalidates earlier passes and in-flight main-source steps that later pass.
They show passed before patch; a final native pass says passed before patch; not predictive.
Show that qualification and the affected steps whole: those checks did not validate the live fix.
Current plans cannot certify commands cheap and side-effect free, so Oberth marks these passes
stale instead of replaying them. Names such as lint or test prove no replay safety. Empty changes
and steps with no main-source input add no stale passes; unresolved scopes are conservative.
Later private checkouts receive the patch. Stale facts survive restarts and later empty fixes.
Review and verify the patch locally, then obtain the fresh unassisted RF as described below;
never describe a stale assisted pass as predicting RF. Promotion still requires unassisted evidence.

assist_count counts attempted interventions, including no-exec resume and unknown dispatch;
several execs in one generation share a cycle. It does not count successful fixes.
A competing resume refuses first, adding none. A refusal after acceptance counts zero when no rerun
was dispatched: refused after accept, no dispatch. Unknown dispatch counts; read the receipt first.
Terminal outcomes come from the helper's generation-bound native output. Missing receipts stay
unknown; neither finalization time nor the reader's clock proves expiry. Persistent receipt failures
leave a hold-report warning in run_get detail; evidence settling and patch cleanup continue.
Show the ordered steps, actors, outcomes and fixed causes from cycle history. Assisted and resumed
runs are never evidence. Assist opt-in alone, with all steps passing and no interventions, stays
ordinary evidence. A count of zero alone does not authorize promotion. Read run_get's
assistance_exclusion reason and step for the frozen cause; promotion refusals identify both.
Schema upgrades freeze recoverable historical causes; absent facts show hold state unknown
and an (unknown) step, distinct from the root command. A hold notice alone proves no expiry;
hold expired requires a recorded expired outcome, independent of finalization time.
Pending or running siblings permit live resume; pre-patch checkouts are qualified if they pass.
Final native receipts must still settle; missing or unresolved receipts refuse resume.
Both offer types pause idle TTL during sibling activity, capped at four hours from first failure.
Native deadlines allow arming. Holds need one second plus the observed command duration remaining.
Lists cap remaining time by the earliest native deadline; short budgets refuse with
"native deadline too soon". Accepted reruns finish under native deadlines; failures after expiry
end assistance.
Native deadlines keep counting; repeated waits, fixes and restarts never renew the TTL or cap.
Default offers use assist.default_ttl_seconds (shipped as 1200 seconds); explicit -o oberth.assist=1
uses assist.ttl_seconds (default 1200 seconds). Read run_hold_list for the hold's remaining time
and expiry. An idle hold occupies its Pod and run capacity; release holds you will not fix with
run_hold_abandon rather than waiting for expiry. Release never reruns the step.
Consumed outputs.result, unresolved output paths and unsupported globals prevent arming; literal
outputs.result text does not. Remaining secret routes refuse assistance. Accept every refusal and
remedy; never bypass it through exec. Never replay an exec after an uncertain reply. Resolve an
uncertain resume by its exact generation and operation receipt before another request.
Inspection uses the step's identity and mounts and can change files and outputs. Secret routes
are excluded; image contents, fetched values and shared state are not certified secret-free.
Same-UID code in a held step is the author's own code; assisted runs are never promotion evidence.
Code inside a held step can interfere with its own hold; assisted runs are never promotion evidence.
Downloaded input artifacts keep their normal mounts in the same Pod across reruns. Each hold
records their content digests; resume refuses if an input changed during that hold. Never replace
them during inspection. Output artifacts are produced by the rerun. The source patch covers only
/work/src, excluding declared output paths; input copies into other source paths can be captured.
Optional inputs refuse assistance. Overlapping source, output or volume paths,
writable mirrors, remount capabilities, credential routes and unresolved origins refuse by input.
Source files are read-only. Write a sibling temporary file, then mv it over the source; do not
attempt an in-place write or change mount permissions. Exec argv needs an explicit shell for this.
Check inspection exit_code even when the tool call succeeds; a lost exec reply means unknown, never
success. A zero inspection exit never resumes the original command or proves its fix; explicitly
resume and observe its result. Read the original container's exit code separately; missing exit
metadata is unknown. The helper's deadline bounds its own wait, not collection or finalization; the
native run result remains authoritative.

At the last hold before final resume, read the complete combined patch with run_patch:
`run_patch` takes id, optional step, sha256, byte_offset and max_bytes. Select one held step when
several holds exist. It returns base_commit, sha256, version, files, bytes, complete, available,
patch and next_byte_offset. Pages are at most 64 KiB. Bind each continuation to the first sha256
and use next_byte_offset as byte_offset; never mix snapshots or use a partial patch.
Reading never resumes or releases.
Preserve the complete local patch copy before final resume. Confirm its sha256 against the final
run_get patch_digest; if different, read and review the complete final patch before committing.
If the required copy is unavailable, stop and follow the refusal remedy.

Patch reads require the same current authority as run_hold_exec on this run, rechecked on every
page. Ordinary run_get access or a notice grants no patch access. Exact run-secret matching checks
the whole patch before any page, including headers and page boundaries; this is defence in depth,
not detection of encoded, transformed or undeclared secrets. Never print secret values or matches.
Sealed patch bytes survive server restart in private, bounded checkpoints until collection or native
loss removes them. Reads still check current authority and run secrets. Missing or corrupt bytes
refuse; historical sealed metadata promises no retained bytes. Keep the local copy before resuming.
For binary changes, revert the binary change before release and request the patch again.
Unsupported files or exceeded bounds refuse the whole patch. Never truncate or bypass a refusal.

Apply and verify the complete patch at base_commit C in a clean local checkout. Show the complete
patch to the person for review before committing, including additions, deletions and executable-bit
changes. Reuse existing consent only when it covers this concrete patch and action.
Make ONE fix commit F from the reviewed patch. Push F with -o oberth.run=1 for
a fresh unassisted RF. Attach independent finished observation to its exact receipt.
RF must have no overlay, cycles or resumed origin. Only RF's passed exact commit can promote;
Never promote a run that held or used assistance, even after it passes.
Confirm delivery through publication.
Oberth never commits, schedules, queues or retries this loop on its own.

## Terminal failed-run retry

For a terminal failed run, fix, commit and after consent push parked without oberth.run.
Then explicitly use
`run_resume {"id":"11111111","commit":"2222222222222222222222222222222222222222"}`.
This mode:"retry" retains passed work and carried state in an Assisted successor R2; it never
creates evidence. Observe R2's exact receipt independently of the predecessor. If R2 fails, fix and
explicitly retry again. Changed pipelines or grants require a full pushed run. Carried caches and
external effects are not fresh evidence.
After R2 passes, reuse exact fresh-run consent already given; if unresolved, collect it with
run_next. Answering never starts RF. Do not request RF without that consent. Then explicitly use
`run_rerun {"id":"22222222"}` once on R2 for a fresh unassisted RF.
Only RF's passed exact commit can promote. The live held-step loop above uses no successor or
pushed checkout handoff.
Explicit -o oberth.assist=1 keeps the full hold TTL. Never rely on zero assist_count alone as
evidence proof: with no interventions the run stays evidence; read the promotion verdict.
