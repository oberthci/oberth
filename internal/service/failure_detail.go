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
		if !redundant[line] && failureLineAddsDetail(line, evidence, redundant) {
			return true
		}
	}
	return false
}

func failureLineAddsDetail(line, evidence string, redundant map[string]bool) bool {
	if line == "" {
		return false
	}
	source, text, ok := strings.Cut(line, ": ")
	if !ok {
		return true
	}
	switch source {
	case "Pod":
		if text == "Failed" && len(redundant) != 0 {
			return false
		}
	case "Workflow", "Workflow node":
		container, message, framed := strings.Cut(text, ": ")
		if framed && strings.Contains("\n"+evidence, "\nContainer "+container+": ") {
			text = message
		}
	default:
		if !strings.HasPrefix(source, "Container ") {
			return true
		}
	}
	return !redundant[text]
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
	if len(redundant) != 0 {
		for _, condition := range []string{"Ready", "ContainersReady"} {
			redundant["Pod condition "+condition+": False PodFailed"] = true
			redundant["Pod condition "+condition+": False PodCompleted"] = true
		}
	}
	return redundant
}
