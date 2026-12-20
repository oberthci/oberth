# Fix-resume metric definitions

| Metric | Unit | Meaning |
| --- | --- | --- |
| Runs in window | run | Runs started in [since, until), using creation time for runs that never started. |
| Assisted runs | run | Runs in the window with assistance requested or used. |
| Failed steps | step | Recorded failed steps on assisted runs. Offer reasons classify failed steps without a retained hold. |
| Runs with failed steps | run | Assisted runs with a recorded step failure. |
| Exec sessions, hold claims and action refusals | action | Recorded executions, accepted claims and refusals. Repeated refusal reasons are folded. |
| Holds offered | hold | Hold generations supported by an offer, a cycle or an acknowledged release. |
| Holds opened | hold | Recorded claim, look, exec or resume on a held generation. |
| Repair tried | hold | An exec, patch or resume was recorded. An exec may only inspect. |
| Patch or resume sent | hold | A patch or resume was submitted, including bound refusals. |
| Holds resumed | cycle | An accepted in-place resume was recorded. |
| Holds passed | cycle | The resumed step passed. Patch digests show a new patch, an earlier patch, or no patch. |
| Resumes | resume | Accepted in-place resumes and runs started from a prior run. |
| Steps continued | step | Observed resumed steps that ran. Successful continuations are those that passed. |
| Patches captured | cycle | Cycles with a sealed patch. |
| Hold outcomes and reasons | hold | Recorded hold generations, including releases, expiries, cancellations and planted exclusions. Superseded holds are a subset of cancellations. |
| Activity and top contributors | actions or holds per run | Exec, offer and resume activity by run. Medians include assisted runs with zero activity. |
| Live and unrenewed issue claims | claim | Current claims by source and unrenewed claims ended in the last 24 hours. |
| Resumed run outcome | run | Final verdict for each run with a resume, counted once. |
| Hold to resume sample counts | hold | Accepted in-place resumes with a measured or unknown hold start interval. |
| Measured and unknown pre-hold time | run | Runs with a passing resume, counted once by whether elapsed time was measured. |
| Red to green episode counts | episode | Closed episodes with or without a passing resume and episodes still open. |
| Hold to resume | seconds | Elapsed time from recorded hold start to accepted resume. |
| Minutes not repeated | run minutes | Largest recorded elapsed time before a passing resume per run. A clean run is still required. |
| Rebuilds avoided | run | Unknown. Records can show the first clean result on the same line after a passing repair. |
| Red to green | minutes per episode | First failure to the next clean pass on its line. A passing resume must occur within that interval. Trial and landing share a line by number. |
