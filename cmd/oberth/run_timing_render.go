package main

import (
	"maps"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// runTimingDetailView leaves the machine record intact and scopes explanations to one rendered run.
func runTimingDetailView(run map[string]any) map[string]any {
	steps, _ := run["steps"].([]any)
	displayed := slices.Clone(steps)
	var caveats []string
	for i, value := range steps {
		step, ok := value.(map[string]any)
		if !ok {
			continue
		}
		original := publicText(step["detail"])
		detail := trimTimingDetail(original, &caveats)
		if detail == original {
			continue
		}
		view := maps.Clone(step)
		view["detail"] = detail
		displayed[i] = view
	}
	if len(caveats) == 0 {
		return run
	}
	view := maps.Clone(run)
	view["steps"] = displayed
	view["detail"] = strings.TrimSpace(publicText(run["detail"]) + "\n" + strings.Join(caveats, "\n"))
	return view
}

func trimTimingDetail(detail string, caveats *[]string) string {
	replacements := map[string]string{
		stepmodel.IncompleteTimingHeading:                                             stepmodel.NativeTimingHeading,
		"Native attempt clocks are inconsistent; elapsed time is unknown.":            "attempt clocks: inconsistent",
		"Native container clocks are inconsistent; elapsed time is unknown.":          "container clocks: inconsistent",
		"Observation gaps remain unknown; cause intervals are observed lower bounds.": "observation gaps: unknown",
		"Some native timing evidence was not retained within the per-run budget.":     "timing evidence: omitted",
	}
	lines := strings.Split(detail, "\n")
	timing := false
	for i, line := range lines {
		timing = timing || line == stepmodel.IncompleteTimingHeading || line == stepmodel.NativeTimingHeading
		if !timing {
			continue
		}
		replacement, ok := replacements[line]
		if !ok {
			continue
		}
		lines[i] = replacement
		if !slices.Contains(*caveats, line) {
			*caveats = append(*caveats, line)
		}
	}
	return strings.Join(lines, "\n")
}
