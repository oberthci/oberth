# Terminal retry

Read before fixing a terminal failure.

For next naming run_resume: fix/commit, push parked; call run_resume with id and pushed SHA.

Alternatively:
Fix locally and commit after consent. Follow the server's resume advice: push -o oberth.resume=1
only for the latest non-default branch failure with resume available and push allowed; otherwise
push -o oberth.run=1 for a full unassisted run, after consent. Default, superseded, expired or
unknown eligibility takes that full-run route.
A retry carries passed work/state in Assisted R2, mode:"retry".
An assisted run is never promotion evidence.
Observe R2's exact receipt independently. If R2 fails, fix and explicitly retry again.
Carried caches and effects are not fresh evidence. After R2 passes, reuse fresh-run consent;
only unresolved consent needs `run_next {"id":"11111111"}`. Acceptance submits nothing.
Do not request RF without that consent. Explicitly use `run_rerun {"id":"22222222"}` on R2
for a full unassisted RF.
