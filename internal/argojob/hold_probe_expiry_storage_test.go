package argojob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/file"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldProbeExpiryAcrossNodeStorage(t *testing.T) {
	failures := reviewRaceFailures()
	for name, failure := range probeDeadlineFailures() {
		failures[name] = failure
	}
	for _, storage := range []string{"inline", "compressed", "offloaded"} {
		for name, failure := range failures {
			t.Run(storage+"/"+name, func(t *testing.T) {
				checkProbeExpiryStorage(t, storage, name, failure)
			})
		}
	}
}

func checkProbeExpiryStorage(t *testing.T, storage, name string, failure error) {
	t.Helper()
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var receipt model.LiveHold
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		receipt = h
		return nil
	}
	w := f.config.Cache.(*fake.Cache).WorkflowObject
	var nodes wf.Nodes
	reads := 0
	f.config.OffloadedNodes = offloadedHoldNodes(func(_ context.Context, uid, version string) (wf.Nodes, error) {
		if uid != string(w.UID) || version != "snapshot-1" {
			return nil, fmt.Errorf("unexpected offload locator %s/%s", uid, version)
		}
		reads++
		return nodes.DeepCopy(), nil
	})
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if receipt.State != "held" || receipt.Generation != f.request.Hold.Generation {
		t.Fatal("hold not confirmed")
	}
	setProbeTerminalReceipt(t, f, "expired")
	nodes = w.Status.Nodes.DeepCopy()
	setProbeNodeStorage(t.Context(), t, w, storage)
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
	want := "DEBUG"
	if name == "transport" {
		want = "ERROR"
	}
	for range 2 {
		now = now.Add(16 * time.Second)
		logs.Reset()
		receipt = model.LiveHold{}
		before := reads
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		checkProbeExpiryReceipt(t, f.request.Hold, receipt)
		if storage == "offloaded" && reads != before+1 {
			t.Fatal("offloaded nodes were read more than once for the observation", reads-before)
		}
		checkProbeRaceLog(t, logs.String(), want)
		if !strings.Contains(logs.String(), failure.Error()) {
			t.Fatal("lost the probe cause", logs.String())
		}
	}
}

func checkProbeExpiryReceipt(t *testing.T, hold, receipt model.LiveHold) {
	t.Helper()
	if receipt.State != "expired" || receipt.Generation != hold.Generation || receipt.PodUID != hold.PodUID {
		t.Fatalf("observer did not receive expiry: %s %d", receipt.State, receipt.Generation)
	}
}

func setProbeNodeStorage(ctx context.Context, t *testing.T, w *wf.Workflow, storage string) {
	t.Helper()
	switch storage {
	case "compressed":
		raw, err := json.Marshal(w.Status.Nodes)
		compositionOK(t, err)
		w.Status.CompressedNodes = file.CompressEncodeString(ctx, string(raw))
		w.Status.Nodes = nil
	case "offloaded":
		w.Status.OffloadNodeStatusVersion = "snapshot-1"
		w.Status.Nodes = nil
	}
}

func TestHoldProbeExpiryArrivesDuringExec(t *testing.T) {
	f, e, logs, now := probeActionFixture(t)
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		setProbeTerminalReceipt(t, f, "expired")
		return context.DeadlineExceeded
	}
	*now = now.Add(time.Second)
	logs.Reset()
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	checkProbeRaceLog(t, logs.String(), "DEBUG")
}

func setProbeTerminalReceipt(t *testing.T, f *liveResumeFixture, outcome string) {
	t.Helper()
	w := f.config.Cache.(*fake.Cache).WorkflowObject
	h := f.request.Hold
	n := w.Status.Nodes[h.NodeID]
	n.Phase = wf.NodeFailed
	if outcome == "passed" {
		n.Phase = wf.NodeSucceeded
	}
	seedTerminalReceipt(t, &n, h, outcome)
	w.Status.Nodes[n.ID] = n
}
