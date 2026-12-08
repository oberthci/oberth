package service

import (
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// Only exact capture boilerplate backed by already disclosed facts is redundant.
// Unknown sources, messages and continuations still warrant operator inspection.
func failureEvidenceAddsDetail(evidence string, facts []stepmodel.FailureFact) bool {
	redundant := redundantFailureText(facts)
	for _, line := range strings.Split(strings.TrimSpace(evidence), "\n") {
		if line == "" {
			continue
		}
		source, text, ok := strings.Cut(line, ": ")
		if !ok {
			return true
		}
		switch source {
		case "Workflow", "Workflow node", "Pod":
		default:
			if !strings.HasPrefix(source, "Container ") {
				return true
			}
		}
		if source == "Pod" && text == "Failed" && len(facts) != 0 {
			continue
		}
		if !redundant[text] {
			return true
		}
	}
	return false
}

func redundantFailureText(facts []stepmodel.FailureFact) map[string]bool {
	redundant := map[string]bool{}
	for _, fact := range facts {
		if fact.Reason != "" {
			redundant[fact.Reason] = true
		}
		if fact.ExitCode != nil {
			code := strconv.FormatInt(int64(*fact.ExitCode), 10)
			redundant[strings.TrimSpace(fact.Reason+" exit "+code)] = true
			redundant[strings.TrimSpace(fact.Reason+" (exit code "+code+")")] = true
		}
	}
	return redundant
}
