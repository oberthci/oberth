package service

import (
	"slices"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// Routine lifecycle evidence backed by disclosed exit facts adds no cluster cause.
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
	if len(redundant) != 0 && routineFailureLine(source, text) {
		return false
	}
	switch source {
	case "Pod":
		if text == "Failed" && len(redundant) != 0 {
			return false
		}
	case "Workflow event WorkflowNodeFailed", "Pod event WorkflowNodeFailed":
		return failureNodeEventAddsDetail(text, evidence, redundant)
	case "Workflow", "Workflow node", "Workflow event WorkflowFailed":
		return workflowFailureAddsDetail(text, evidence, redundant)
	default:
		if !strings.HasPrefix(source, "Container ") {
			return true
		}
	}
	return !redundant[text]
}

func failureNodeEventAddsDetail(text, evidence string, redundant map[string]bool) bool {
	if len(redundant) == 0 || !strings.HasPrefix(text, "Failed node ") {
		return true
	}
	_, message, framed := strings.Cut(text, ": ")
	return framed && workflowFailureAddsDetail(message, evidence, redundant)
}

func workflowFailureAddsDetail(text, evidence string, redundant map[string]bool) bool {
	if len(redundant) == 0 {
		return true
	}
	if child, ok := strings.CutPrefix(text, "child '"); ok {
		name, failed := strings.CutSuffix(child, "' failed")
		if failed && name != "" && !strings.ContainsAny(name, "' \t\r\n") {
			return false
		}
	}
	return !redundant[workflowFailureText(text, evidence)]
}

func workflowFailureText(text, evidence string) string {
	container, message, framed := strings.Cut(text, ": ")
	if framed && strings.Contains("\n"+evidence, "\nContainer "+container+": ") {
		return message
	}
	return text
}

// These lines remain private; they only change whether operator inspection helps.
func routineFailureLine(source, text string) bool {
	switch source {
	case "Pod event Scheduled", "Pod event PodScheduled", "Pod event Pulling", "Pod event Pulled", "Pod event Created", "Pod event Started",
		"Workflow event WorkflowRunning", "Workflow event WorkflowNodeRunning", "Workflow event WorkflowNodeSucceeded", "Pod event WorkflowNodeRunning":
		return true
	case "Pod condition Ready", "Pod condition ContainersReady":
		return text == "False" || text == "False ContainersNotReady" || strings.HasPrefix(text, "False ContainersNotReady containers with unready status: [") && strings.HasSuffix(text, "]")
	case "Pod condition PodReadyToStartContainers":
		return slices.Contains([]string{"False", "False PodSandboxNotReady pod sandbox is not ready"}, text)
	case "Pod condition PodScheduled":
		return text == "True"
	case "Pod event BackOff":
		return strings.HasPrefix(text, "Back-off ") && strings.Contains(text, "restarting failed container")
	}
	if strings.HasPrefix(source, "Container waiting ") {
		return strings.HasPrefix(text, "CrashLoopBackOff Back-off ") && strings.Contains(text, "restarting failed container")
	}
	return false
}

func redundantFailureText(facts []stepmodel.FailureFact) map[string]bool {
	redundant := map[string]bool{}
	for _, fact := range facts {
		// Cluster causes such as OOM and eviction still merit operator inspection,
		// even when their catalogue reason is also visible in the scoped facts.
		if fact.Reason != "" && fact.Reason != "Error" && fact.Reason != "Failed" {
			continue
		}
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
