# Retry

Read before fixing a terminal failure.

If next names run_resume: fix/commit, push parked; run_resume with id and pushed SHA.

After fix/commit consent, follow the server's resume advice:
`git push oberth HEAD -o oberth.resume=1`
only for the latest non-default branch failure with resume available and push allowed; otherwise
`git push oberth HEAD -o oberth.run=1` for a full unassisted run, after consent. Default,
superseded, expired or
unknown eligibility takes that full-run route.
Retry carries passed work/state in Assisted R2, mode:"retry".
An assisted run is never promotion evidence.
Observe R2's receipt. If R2 fails, fix and explicitly retry again.
Carried effects are not fresh evidence. After R2 passes reuse fresh-run consent;
otherwise ask via `run_next {"id":"11111111"}`. Acceptance submits nothing.
Do not request RF without that consent. Use `run_rerun {"id":"22222222"}` on R2
for full unassisted RF.
