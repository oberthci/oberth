package stateport

import "github.com/oberthci/oberth/internal/model"

func assistStatDefinitions() []model.AssistStatDefinition {
	return []model.AssistStatDefinition{
		{Metric: "Holds offered", Unit: "hold", Meaning: "Failed steps with a recorded hold generation, deduplicated against cycle records."},
		{Metric: "Holds opened", Unit: "hold", Meaning: "Recorded claim, look, exec or resume on a held generation."},
		{Metric: "Repair tried", Unit: "hold", Meaning: "An exec, patch or resume was recorded. An exec may only inspect."},
		{Metric: "Patch or resume sent", Unit: "hold", Meaning: "A patch or resume was submitted, including bound refusals."},
		{Metric: "Holds resumed", Unit: "cycle", Meaning: "An accepted in-place resume was recorded."},
		{Metric: "Holds passed", Unit: "cycle", Meaning: "The resumed step passed. Patch digests show a new patch, an earlier patch, or no patch."},
		{Metric: "Resumed run outcome", Unit: "run", Meaning: "Final verdict for each run with a resume, counted once."},
		{Metric: "Hold to resume", Unit: "seconds", Meaning: "Elapsed time from recorded hold start to accepted resume."},
		{Metric: "Minutes not repeated", Unit: "run minutes", Meaning: "Largest recorded elapsed time before a passing resume per run. A clean run is still required."},
		{Metric: "Rebuilds avoided", Unit: "run", Meaning: "Unknown. Records can show the outcome of the next clean run on the same line."},
		{Metric: "Red to green", Unit: "minutes per episode", Meaning: "First failed or held run to the end of the next clean pass on its line. Trial and landing share a line by number."},
	}
}
