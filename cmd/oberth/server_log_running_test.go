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
	reader, run, pods, entry := liveServerLogReader(t)
	saveReaderStep(t, reader, run, stepmodel.RunStep{Path: entry.Step, Name: "build", Status: stepmodel.StepRunning, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName, Status: stepmodel.StepRunning}}})
	pods.Object.Status.ContainerStatuses[0].Ready = false
	out, err := reader.Read(liveLogContext(t), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
	if err != nil || out.Content != "" || pods.Opens != 0 || !out.Meta.Follow || len(out.Containers) != 1 || out.Containers[0].NodeID != entry.NodeID || out.Containers[0].Container != "main" {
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

func TestLogStreamUsesNewestPodForSameNode(t *testing.T) {
	f, pods, caller := heldLogReader(t)
	f.owner.service = f.svc
	entries, err := f.owner.c.logs.Containers(t.Context(), f.run.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	next := entries[0]
	pods.Object.UID = "replacement"
	next.PodUID, next.State = "replacement", runlog.Following
	if err := f.owner.c.logs.Track(t.Context(), f.run.ID, []runlog.ContainerLog{next}); err != nil {
		t.Fatal(err)
	}
	f.owner.c.logs.KeepFollowing(f.run.ID, []runlog.ContainerLog{next})
	result, err := (serverLogs{f.owner}).Read(liveLogContext(t), f.run, apicontract.RunLogsArgs{ID: f.run.ID, Step: next.Step, NodeID: next.NodeID, Raw: true, Tail: new(true)})
	if err != nil || !result.Meta.Follow {
		t.Fatal("replacement step has no live target", result, err)
	}
	source, err := (serverStreams{f.owner}).OpenLog(liveLogContext(t), caller, apicontract.ContainerArgs{ID: f.run.ID, NodeID: next.NodeID, Container: next.Container, Follow: true})
	if err != nil {
		t.Fatal("stream did not select the replacement Pod", err)
	}
	defer source.Close()
	body := make([]byte, len(pods.text))
	if _, err := io.ReadFull(source, body); err != nil || string(body) != pods.text {
		t.Fatal("replacement Pod output was lost", string(body), err)
	}
}
