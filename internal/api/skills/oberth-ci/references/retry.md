# Terminal failed-run retry

For a terminal failed run, fix, commit and after consent push with -o oberth.resume=1.
It requests CI: the latest failed branch run resumes through Argo retry when the pipeline,
grants and native window allow it. Otherwise the receipt says why it started a full run.
A retry carries passed work/state in Assisted R2, mode:"retry".
An assisted run is never promotion evidence.
Observe R2's exact receipt independently. If R2 fails, fix and explicitly retry again.
Carried caches and effects are not fresh evidence. After R2 passes, reuse fresh-run consent;
only unresolved consent needs `run_next {"id":"11111111"}`. Acceptance submits nothing.
Do not request RF without that consent. Explicitly use `run_rerun {"id":"22222222"}` on R2
for a full unassisted RF. Manual terminal retry remains `run_resume` with the fix commit.
