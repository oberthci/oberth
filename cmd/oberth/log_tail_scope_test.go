package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunningTailExplicitContainerRetainsReleasedError(t *testing.T) {
	reader, run, pods, entry := liveServerLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	q := apicontract.RunLogsArgs{ID: run.ID, NodeID: entry.NodeID, Container: entry.Container, Tail: new(true)}
	out, err := reader.Read(liveLogContext(t), run, q)
	if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidTransition || publicerr.Classify(err).Reason() != "step is running" || !out.Meta.Follow || out.Meta.LivePreview || pods.Opens != 0 {
		t.Fatal("explicit container tail changed the released refusal", out, err, pods.Opens)
	}
}

func TestLogEmptyResultKeepsDisplayReasonPrecedence(t *testing.T) {
	for _, tail := range []bool{false, true} {
		b := fake.Bindings()
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}}
		b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{DisplayReason: "Run logs have been purged.", Meta: logcontract.Meta{Reason: "step output is being copied"}}}
		app, out, diagnostic := fixture(t, b)
		args := []string{"log", "run", "build"}
		if tail {
			args = append(args, "--tail")
		}
		if code := app.run(t.Context(), args); code != 0 || !strings.Contains(out.String(), "Run logs have been purged.\n") || strings.Contains(out.String(), "step output is being copied") {
			t.Fatal("log finalization lost its display reason", tail, code, out.String(), diagnostic.String())
		}
	}
}
