package api_test

import (
	"fmt"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const logPanePod = "oberth-colors-fix-command-output-2342-workflow-step-test-3958472931"

// Match native log ordering: the assist installer precedes the command container.
func logPaneSelectors(node string) []stepmodel.LogSelector {
	return []stepmodel.LogSelector{
		{NodeID: node, PodName: logPanePod, Container: "oberth-hold-install"},
		{NodeID: node, PodName: logPanePod, Container: "main"},
		{NodeID: node, PodName: logPanePod, Container: "oberth-pod-evidence"},
	}
}

func logPaneContainers() apicontract.ContainerPage {
	var containers []apicontract.Container
	for _, source := range append(logPaneSelectors("attempt-one"), logPaneSelectors("attempt-two")...) {
		containers = append(containers, apicontract.Container{NodeID: source.NodeID, PodName: source.PodName, Container: source.Container})
	}
	return apicontract.ContainerPage{Containers: containers}
}

func logPaneRuns(base apicontract.RunRecord) []apicontract.RunRecord {
	var runs []apicontract.RunRecord
	for i, status := range []stepmodel.StepStatus{stepmodel.StepHeld, stepmodel.StepFailed, stepmodel.StepPassed, stepmodel.StepPassed} {
		run := base
		run.RunSummary = base.Clone()
		run.ID = strings.Repeat(fmt.Sprintf("2342000%d", i+1), 4)
		run.Status = stepmodel.RunStatus(status)
		run.Held = i == 0
		if run.Held {
			run.Status = stepmodel.RunRunning
		}
		run.DisplayReason = ""
		if i >= 2 {
			run.Failure = nil
		}
		step := run.Steps[2].Clone()
		step.Status, step.DisplayReason, step.Detail = status, "", ""
		end := step.StartedAt.Add(760 * time.Second)
		step.FinishedAt = &end
		run.FinishedAt = &end
		if i == 2 {
			step.Name = "format"
		}
		step.Attempts = []stepmodel.StepAttempt{{NodeID: "command-one", PodName: logPanePod, Attempt: 1, Status: stepmodel.StepFailed}, {NodeID: "command-two", PodName: logPanePod, Status: status, Attempt: 2}}
		step.Logs = append(logPaneSelectors("command-one"), logPaneSelectors("command-two")...)
		if i == 3 {
			step.AssistCount, step.AssistState = 1, "resumed, passed"
			run.AssistCount = 1
		}
		run.Steps = []stepmodel.RunStep{step}
		run.LogicalStepCounts = stepmodel.LogicalStepCounts{Total: 1, Exact: true}
		switch status {
		case stepmodel.StepHeld:
			run.Running = 1
			run.Failure = nil
		case stepmodel.StepFailed:
			run.Failed = 1
			run.Failure = &stepmodel.FailureRecord{Step: step.Path, Name: step.Name, NodeID: "command-two"}
		case stepmodel.StepPassed:
			run.Passed = 1
		}
		runs = append(runs, run)
	}
	return runs
}

func logPaneHold(id string) model.LiveHold {
	return model.LiveHold{HeldNotice: model.HeldNotice{RunID: id, Step: "x-test", NodeID: "command-two", PodUID: "command-pod-uid", Generation: 7, Actionable: true}, PodName: logPanePod, RemainingMS: 600000}
}

func logPaneOutput(q apicontract.RunLogsArgs) apicontract.LogResult {
	unscoped := q.NodeID == ""
	if unscoped {
		q.NodeID = "command-two"
	}
	if q.Container == "" {
		q.Container = "main"
	}
	result := apicontract.LogResult{Meta: logcontract.Meta{ScanComplete: true, BytesExact: true}, Containers: []apicontract.Container{{NodeID: q.NodeID, Container: q.Container}}}
	if q.Container != "main" {
		return result
	}
	label, size := "two", int64(2048)
	if q.NodeID == "command-one" {
		label, size = "one", 1024
	}
	result.Content = "command attempt " + label + "\n"
	if q.ByteOffset == nil {
		result.Meta.HasMore, result.Meta.NextByteOffset = true, 512
	} else {
		result.Content = "earlier " + result.Content
	}
	if strings.HasPrefix(q.ID, "23420004") {
		result.Content += "##### Oberth assist cycle 1\nresuming step\nresumed command output\n"
		result.Meta.AssistLines = []int{1, 2}
	}
	if unscoped {
		result.Content = "command attempt one\n" + result.Content
		size += 1024
	}
	result.Usage = &logcontract.Usage{Body: logcontract.StorageBytes{Logical: size}}
	return result
}
