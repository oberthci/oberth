# Retry

Fix and commit after consent.
If next names run_resume, push parked, then call run_resume with id and pushed SHA.

Follow the server's resume advice. Use `git push oberth HEAD -o oberth.resume=1`
only for the latest non-default branch failure with resume available and push allowed.
Resume needs passed work and all failed steps to have started after the run's midpoint.
Missing timing means a full run. The count includes unstarted steps.
If the run is still finishing, read run_get again and follow its next line.
Otherwise push with `-o oberth.run=1` after consent. Receipts explain full-run fallback.
A retry carries passed work/state in Assisted R2, mode:"retry".
An assisted run is never promotion evidence.
Observe R2's exact receipt. If R2 fails, follow its advice.
Carried caches/effects are not fresh evidence. After R2 passes reuse consent for RF;
unresolved consent needs `run_next {"id":"11111111"}`. Acceptance submits nothing.
Do not request RF without that consent. Use `run_rerun {"id":"22222222"}` on R2
for full unassisted RF.
