package main

import (
	"github.com/oberthci/oberth/internal/actor"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestServerLogReadOffersTheLiveAuthoredContainer(t *testing.T) {
	reader, run := realServerLogReader(t)
	entry := runlog.ContainerLog{NodeID: "running", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "ci", Container: "main", Main: true, State: runlog.Following}
	saveReaderStep(t, reader, run, stepmodel.RunStep{Path: entry.Step, Name: "build", Status: stepmodel.StepRunning, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, Status: stepmodel.StepRunning}}})
	if err := reader.owner.c.logs.Track(t.Context(), run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	out, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
	if err != nil || !out.Meta.Follow || len(out.Containers) != 1 || out.Containers[0].NodeID != entry.NodeID || out.Containers[0].Container != "main" {
		t.Fatal("running output has no live target", out, err)
	}
}

func TestServerLogStreamAssistSequence(t *testing.T) {
	reader, run := realServerLogReaderFor(t, starterWorkflow(), strings.Repeat("a", 32))
	reader.owner.service = failedMainLogService(t, reader)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
	entry := runlog.ContainerLog{NodeID: "held", Step: run.Admission.Plan.Entries[0].Path, PodUID: "uid", PodName: "pod", Namespace: "runs", Container: "main", Main: true, State: runlog.Following}
	if err := reader.owner.c.logs.Track(t.Context(), run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	streams := serverStreams(reader)
	q := apicontract.ContainerArgs{ID: run.ID, NodeID: entry.NodeID, Container: entry.Container}
	for _, sequence := range []int64{0, 1, 2} {
		if sequence > 0 {
			if err := reader.owner.c.logs.Assist(t.Context(), run.ID, entry, runlog.AssistCapture{Source: io.NopCloser(strings.NewReader("held output\n")), Sequence: sequence, Banner: "##### Oberth assist cycle\nresuming step\n"}); err != nil {
				t.Fatal(err)
			}
		}
		got, err := streams.CheckLog(t.Context(), caller, q)
		if err != nil || got != sequence {
			t.Fatal("stream check missed retained assist sequence", got, sequence, err)
		}
		other := q
		other.Container = "other"
		got, err = streams.CheckLog(t.Context(), caller, other)
		if err != nil || got != 0 {
			t.Fatal("checkpoint crossed container identities", got, err)
		}
	}
	if err := reader.owner.c.logs.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := streams.CheckLog(t.Context(), caller, q)
	if err != nil || got != 2 {
		t.Fatal("stream check performed retained storage I/O", got, err)
	}
}
