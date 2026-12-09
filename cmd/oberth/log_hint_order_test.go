package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailedLogSelectionUsesLatestHintForSelectedAttempt(t *testing.T) {
	entries := []runlog.ContainerLog{{NodeID: "new", Container: "main", Main: true}}
	for _, tc := range []struct {
		name, node, want string
		logs             []stepmodel.LogSelector
	}{
		{"completed init then main", "", "", []stepmodel.LogSelector{{NodeID: "new", Container: "init"}, {NodeID: "new", Container: "main"}}},
		{"main then failed init", "", "init", []stepmodel.LogSelector{{NodeID: "new", Container: "main"}, {NodeID: "new", Container: "init"}}},
		{"explicit old attempt", "old", "wait", []stepmodel.LogSelector{{NodeID: "old", Container: "wait"}, {NodeID: "new", Container: "main"}}},
		{"latest attempt only", "", "", []stepmodel.LogSelector{{NodeID: "new", Container: "main"}, {NodeID: "old", Container: "wait"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed,
				Attempts: []stepmodel.StepAttempt{{NodeID: "old", Status: stepmodel.StepFailed}, {NodeID: "new", Status: stepmodel.StepFailed}}, Logs: tc.logs}
			chosen, _ := defaultLogContainer([]stepmodel.RunStep{step}, logcontract.Selector{Step: "build", StepSet: true, NodeID: tc.node}, entries)
			if chosen.Container != tc.want {
				t.Fatal("wrong failure source", chosen, tc.want)
			}
		})
	}
}

func TestRetainedAuthoredExitOverridesStartupHintOrder(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"exited with code 123", "out of memory"} {
		t.Run(reason, func(t *testing.T) {
			reader, run := realServerLogReader(t)
			run.Status = stepmodel.RunFailed
			step := stepmodel.RunStep{Path: run.Admission.Plan.Entries[0].Path, Name: "build", Status: stepmodel.StepFailed, AttemptCount: 1,
				DisplayReason: reason, FailureClass: stepmodel.FailureAuthor,
				Attempts: []stepmodel.StepAttempt{{NodeID: "node", Status: stepmodel.StepFailed}},
				Logs:     []stepmodel.LogSelector{{NodeID: "node", Container: "main"}, {NodeID: "node", Container: "init"}}}
			saveReaderStep(t, reader, run, step)
			captureFailedMain(t, reader, run)
			logs, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
			if err != nil || logs.Content != failedMainOutput || len(logs.Containers) != 0 {
				t.Fatal("retained authored exit selected startup output", logs, err)
			}
			logs, err = reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build", Container: "init"})
			if err != nil || logs.Content != "" {
				t.Fatal("explicit init selection was replaced", logs, err)
			}
		})
	}
}

func TestAuthoredExitDoesNotReplaceExplicitOlderFailure(t *testing.T) {
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed,
		DisplayReason: "exited with code 123", FailureClass: stepmodel.FailureAuthor,
		Attempts: []stepmodel.StepAttempt{{NodeID: "old", Status: stepmodel.StepFailed}, {NodeID: "new", Status: stepmodel.StepFailed}},
		Logs:     []stepmodel.LogSelector{{NodeID: "old", Container: "init"}, {NodeID: "new", Container: "main"}}}
	selector := logcontract.Selector{Step: "build", StepSet: true, NodeID: "old"}
	entries := []runlog.ContainerLog{{NodeID: "old", Container: "main", Main: true}, {NodeID: "new", Container: "main", Main: true}}
	chosen, _ := defaultLogContainer([]stepmodel.RunStep{step}, selector, entries)
	if chosen.NodeID != "old" || chosen.Container != "init" {
		t.Fatal("latest authored exit replaced selected older failure", chosen)
	}
}

func TestExitLogSelectionStillRequiresAuthoredRole(t *testing.T) {
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed,
		DisplayReason: "exited with code 123", FailureClass: stepmodel.FailureAuthor,
		Attempts: []stepmodel.StepAttempt{{NodeID: "node", Status: stepmodel.StepFailed}},
		Logs:     []stepmodel.LogSelector{{NodeID: "node", Container: "main"}}}
	entries := []runlog.ContainerLog{{NodeID: "node", Container: "main", Main: false}}
	chosen, _ := defaultLogContainer([]stepmodel.RunStep{step}, logcontract.Selector{Step: "build", StepSet: true}, entries)
	if chosen.Container != "main" {
		t.Fatal("exit text assigned an authored role", chosen)
	}
}

func TestFailedInitOutputSurvivesAuthorClassification(t *testing.T) {
	for _, reason := range []string{"failed before starting", "init container failed"} {
		t.Run(reason, func(t *testing.T) {
			reader, run := realServerLogReader(t)
			run.Status = stepmodel.RunFailed
			step := stepmodel.RunStep{Path: run.Admission.Plan.Entries[0].Path, Name: "build", Status: stepmodel.StepFailed, AttemptCount: 1,
				DisplayReason: reason, FailureClass: stepmodel.FailureAuthor,
				Attempts: []stepmodel.StepAttempt{{NodeID: "node", Status: stepmodel.StepFailed}},
				Logs:     []stepmodel.LogSelector{{NodeID: "node", Container: "main"}, {NodeID: "node", Container: "init-artifact-oberth"}}}
			saveReaderStep(t, reader, run, step)
			captureReaderContainers(t, reader, run)
			logs, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
			if err != nil || logs.Content != "init-artifact-oberth output\n" || len(logs.Containers) != 1 {
				t.Fatal("author classification hid an actual init failure", logs, err)
			}
		})
	}
}
