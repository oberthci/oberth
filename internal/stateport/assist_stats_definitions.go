package stateport

import "github.com/oberthci/oberth/internal/model"

func assistStatDefinitions() []model.AssistStatDefinition {
	return []model.AssistStatDefinition{
		{Metric: "Runs in window", Unit: "run", Meaning: "Runs created in the selected window and scope, including assisted and unassisted runs."},
		{Metric: "Assisted runs", Unit: "run", Meaning: "Runs in the window with assistance requested or used."},
		{Metric: "Failed steps", Unit: "step", Meaning: "Recorded failed steps on assisted runs. Offer reasons classify failed steps without a retained hold."},
		{Metric: "Runs with failed steps", Unit: "run", Meaning: "Assisted runs with a recorded step failure."},
		{Metric: "Exec sessions, hold claims and action refusals", Unit: "action", Meaning: "Recorded executions, accepted claims and refusals. Repeated refusal reasons are folded."},
		{Metric: "Holds offered", Unit: "hold", Meaning: "Hold generations supported by an offer, a cycle or an acknowledged release."},
		{Metric: "Holds opened", Unit: "hold", Meaning: "Recorded claim, look, exec or resume on a held generation."},
		{Metric: "Repair tried", Unit: "hold", Meaning: "An exec, patch or resume was recorded. An exec may only inspect."},
		{Metric: "Patch or resume sent", Unit: "hold", Meaning: "A patch or resume was submitted, including bound refusals."},
		{Metric: "Holds resumed", Unit: "cycle", Meaning: "An accepted in-place resume was recorded."},
		{Metric: "Holds passed", Unit: "cycle", Meaning: "The resumed step passed. Patch digests show a new patch, an earlier patch, or no patch."},
		{Metric: "Resumes", Unit: "resume", Meaning: "Accepted in-place resumes and runs started from a prior run."},
		{Metric: "Steps continued", Unit: "step", Meaning: "Observed resumed steps that ran. Successful continuations are those that passed."},
		{Metric: "Patches captured", Unit: "cycle", Meaning: "Cycles with a sealed patch."},
		{Metric: "Hold outcomes and reasons", Unit: "hold", Meaning: "Recorded hold generations, including releases, expiries, cancellations and planted exclusions. Superseded holds are a subset of cancellations."},
		{Metric: "Activity and top contributors", Unit: "actions or holds per run", Meaning: "Exec, offer and resume activity by run. Medians include assisted runs with zero activity."},
		{Metric: "Live and unrenewed issue claims", Unit: "claim", Meaning: "Current claims by source and unrenewed claims ended in the last 24 hours."},
		{Metric: "Resumed run outcome", Unit: "run", Meaning: "Final verdict for each run with a resume, counted once."},
		{Metric: "Hold to resume sample counts", Unit: "hold", Meaning: "Accepted in-place resumes with a measured or unknown hold start interval."},
		{Metric: "Measured and unknown pre-hold time", Unit: "run", Meaning: "Runs with a passing resume, counted once by whether elapsed time was measured."},
		{Metric: "Red to green episode counts", Unit: "episode", Meaning: "Closed episodes with or without a passing resume and episodes still open."},
		{Metric: "Hold to resume", Unit: "seconds", Meaning: "Elapsed time from recorded hold start to accepted resume."},
		{Metric: "Minutes not repeated", Unit: "run minutes", Meaning: "Largest recorded elapsed time before a passing resume per run. A clean run is still required."},
		{Metric: "Rebuilds avoided", Unit: "run", Meaning: "Unknown. Records can show the first clean result on the same line after a passing repair."},
		{Metric: "Red to green", Unit: "minutes per episode", Meaning: "First failure to the next clean pass on its line. A passing resume must occur within that interval. Trial and landing share a line by number."},
	}
}
