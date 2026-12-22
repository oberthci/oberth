# Retry

Fix and commit after consent.
If next names run_resume, park the push; call it with id and pushed SHA.

Follow the server's resume advice. Use `git push oberth HEAD -o oberth.resume=1`
only for the latest non-default branch failure with resume available and push allowed.
Resume needs passed work and failures after the midpoint. The count includes unstarted steps.
No timing: full run. Still finishing: read run_get.
Otherwise push with `-o oberth.run=1` after consent. Receipts explain full-run fallback.
A retry is Assisted R2, mode:"retry".
An assisted run is never promotion evidence.
Observe R2's exact receipt. If R2 fails, follow its advice.
Carried caches/effects are not fresh evidence. After R2 passes reuse consent for RF;
unresolved consent needs `run_next {"id":"11111111"}`. Acceptance submits nothing.
Do not request RF without that consent. For full unassisted RF use
`run_rerun {"id":"22222222"}` on R2.
