package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestSealedPatchDeliveryAfterServerRestart(t *testing.T) {
	t.Parallel()
	f := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, f, io.Discard)
	configurePatchChannels(t, &config, workflow, f.o.c.clock.Now)
	config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(filepath.Dir(f.o.c.config.DatabaseFile), "assist-patches"))
	dispatches := checkpointTransport(t, &config)
	native := newTestExecutor(t, config)
	r, err := f.o.c.store.Run(t.Context(), "abcdef1234567890abcdef1234567890")
	if err != nil {
		t.Fatal(err)
	}
	binding := recordedRunBinding(r)
	holds, err := native.Holds(t.Context(), binding)
	if err != nil || len(holds) != 1 {
		t.Fatal("live hold missing", holds, err)
	}
	h := holds[0]
	err = native.HoldResume(t.Context(), argojob.HoldResumeRequest{Binding: binding, Hold: h, BeforeResume: func(ctx context.Context) (string, error) {
		current, err := f.o.c.store.Run(ctx, r.ID)
		if err != nil {
			return "", err
		}
		err = f.o.c.store.Assist(ctx, stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: current.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: binding.Workflow.UID, Generation: h.Generation}})
		return "resume-op", err
	}, BeforeDispatch: func(context.Context) error { return nil }})
	if err != nil || *dispatches != 1 {
		t.Fatal("sealed resume failed", *dispatches, err)
	}
	assertCheckpointOutsideDatabase(t, f)
	// Fresh store pools and a fresh executor have neither cached patch bytes nor
	// a live native client. Only the durable cycle and private checkpoint survive.
	reopened, err := store.Open(t.Context(), f.o.c.config.DatabaseFile, store.DefaultOptions(f.o.c.clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	config.Runs, config.Cache, config.Pods, config.Workflows = reopened, nil, nil, nil
	config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(filepath.Dir(f.o.c.config.DatabaseFile), "assist-patches"))
	native = newTestExecutor(t, config)
	r, err = reopened.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	source := r.Admission.SourceBindings[0]
	body, _, err := config.AssistSource(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	stage, err := native.AssistStage(t.Context(), argojob.AssistDelivery{AssistRequested: true, RunID: r.ID, Namespace: binding.Workflow.Namespace, Workflow: binding.Workflow.Name, UID: binding.Workflow.UID, PodUID: "later-consumer"}, source, body)
	if err != nil {
		_ = body.Close()
		t.Fatal("restart lost sealed overlay without held Pod", err)
	}
	defer stage.Body.Close()
	assertRestartedOverlay(t, stage)
	if *dispatches != 1 {
		t.Fatal("recovery dispatched a rerun")
	}
}

func assertCheckpointOutsideDatabase(t *testing.T, f deliveryFixture) {
	t.Helper()
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(f.o.c.config.DatabaseFile + suffix)
		if err != nil {
			t.Fatal(err)
		}
		assertCheckpointBytesAbsent(t, raw)
	}
	var archive bytes.Buffer
	_, err := f.o.c.store.Snapshot(t.Context(), stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema, WithHistory: true}, &archive)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(archive.Bytes()))
	for {
		_, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		assertCheckpointBytesAbsent(t, raw)
	}
}

func assertCheckpointBytesAbsent(t *testing.T, raw []byte) {
	t.Helper()
	for _, value := range []string{patchChannelCanary, base64.StdEncoding.EncodeToString([]byte(patchChannelCanary + "\n"))} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatal("private checkpoint bytes entered database/WAL/backup")
		}
	}
}

func checkpointTransport(t *testing.T, config *argojob.Config) *int {
	t.Helper()
	dispatches := new(int)
	pods := config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		id := ""
		for i, arg := range q.Command {
			if arg == "--operation-id" && i+1 < len(q.Command) {
				id = q.Command[i+1]
			}
		}
		frame := map[string]any{"t": "exit", "generation": 1, "operation_id": id}
		switch q.Command[1] {
		case "status":
			if id == "" {
				return transport(ctx, q)
			}
			frame["t"] = "held"
		case "capture":
			capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{patchChannelPath: {File: assistpatch.File{Data: []byte(patchChannelCanary + "\n")}}}}
			if err := json.NewEncoder(q.Out).Encode(capture); err != nil {
				return err
			}
		case "rerun":
			*dispatches++
			frame["t"] = "rerunning"
		default:
			return transport(ctx, q)
		}
		if _, err := io.WriteString(q.Err, "oberth-hold: "); err != nil {
			return err
		}
		return json.NewEncoder(q.Err).Encode(frame)
	}
	return dispatches
}

func assertRestartedOverlay(t *testing.T, stage argojob.AssistOverlay) {
	t.Helper()
	gz, err := gzip.NewReader(stage.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(tr)
	if err != nil || h.Name != patchChannelPath || string(got) != patchChannelCanary+"\n" {
		t.Fatal("restart delivered unpatched source", h.Name, string(got), err)
	}
}
