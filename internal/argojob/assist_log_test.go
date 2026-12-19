package argojob_test

import (
	"context"
	"errors"
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
)

type assistLogPods struct {
	*fake.Pods
	body    string
	failure error
}

func (p assistLogPods) Logs(_ context.Context, _ string, options core.PodLogOptions) (io.ReadCloser, error) {
	if options.Follow {
		return nil, errors.New("checkpoint must not follow")
	}
	return io.NopCloser(strings.NewReader(p.body)), p.failure
}

func TestAssistResumeRetainsBeforeDispatch(t *testing.T) {
	f := liveResume(t)
	f.request.Hold.OriginalExit = 1
	logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
	compositionOK(t, err)
	defer logs.Close()
	original := "vet: undefined: Mean\noberth-hold: command exited 1; held\n"
	f.config.Logs = logs
	runs := &singleBannerRead{assistRuns: f.config.Runs}
	f.config.Runs = runs
	f.config.Pods = assistLogPods{Pods: f.pods, body: original}
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			body, meta, err := logs.Read(ctx, f.request.Binding.RunID, runlog.ReadRequest{Selector: runlog.Selector{Step: f.request.Hold.Step}, Filter: runlog.Filter{Limit: 100}})
			if err != nil || !strings.HasPrefix(string(body), original) || !strings.Contains(string(body), "##### Oberth assist cycle 1 (operator operator) #####") || len(meta.AssistLines) == 0 {
				t.Fatal("dispatch preceded trusted log checkpoint", string(body), meta, err)
			}
			if !strings.Contains(string(body), "\n- failed: exit 1\n") {
				t.Fatal("recorded failure lost before fix dispatch", string(body))
			}
		}
		return transport(ctx, q)
	}
	compositionOK(t, newTestExecutor(t, f.config).HoldResume(t.Context(), f.request))
	// Each live readiness fence now reads the exact durable cycle as well.
	if runs.cycleReads != 4 {
		t.Fatal("cycle readiness or ownership fence was skipped", runs.cycleReads)
	}
	if runs.bannerReads != 1 {
		t.Fatal("retained banner was reread", runs.bannerReads)
	}
	h := f.request.Hold
	entry := runlog.ContainerLog{NodeID: h.NodeID, Step: h.Step, PodUID: h.PodUID, PodName: h.PodName, Namespace: f.request.Binding.Workflow.Namespace, Container: "main", Main: true, FinalExit: new(0)}
	compositionOK(t, runlog.Archive(t.Context(), logs, runlog.SourceCapture{RunID: h.RunID, Container: entry, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(original + "rerun stdout\nrerun stderr\n")), nil
	}}))
	body, _, err := logs.Read(t.Context(), h.RunID, runlog.ReadRequest{Selector: runlog.Selector{Step: h.Step}, Filter: runlog.Filter{Limit: 100}})
	if err != nil || !strings.Contains(string(body), "resuming step\nrerun stdout\nrerun stderr\n##### Oberth step exited 0\n") || strings.Count(string(body), "undefined: Mean") != 1 {
		t.Fatal(string(body), err)
	}
}

func TestAssistLogFailurePreventsDispatch(t *testing.T) {
	for _, storeFailure := range []bool{false, true} {
		t.Run(fmt.Sprint(storeFailure), func(t *testing.T) {
			f := liveResume(t)
			logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
			compositionOK(t, err)
			defer logs.Close()
			f.config.Logs = logs
			f.config.Pods = assistLogPods{Pods: f.pods, failure: errors.New("logs unavailable")}
			if storeFailure {
				compositionOK(t, logs.Close())
			}
			err = newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
			if storeFailure {
				if err == nil || f.dispatches != 0 {
					t.Fatal("rerun escaped failed store", err, f.dispatches)
				}
				return
			}
			if err != nil || f.dispatches != 1 {
				t.Fatal("source read error blocked dispatch", err, f.dispatches)
			}
			body, meta, err := logs.Read(t.Context(), f.request.Binding.RunID, runlog.ReadRequest{Selector: runlog.Selector{Step: f.request.Hold.Step}, Filter: runlog.Filter{Limit: 100}})
			if err != nil || !strings.Contains(string(body), "checkpoint output unavailable") || !strings.Contains(string(body), "resuming step") || meta.Reason == "" {
				t.Fatal("source loss was not recorded", string(body), meta, err)
			}
		})
	}
}

func TestAssistFinalExitSurvivesCollection(t *testing.T) {
	db, f, b, pod := collectionFixture(t)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
	compositionOK(t, err)
	defer logs.Close()
	logs.BindArchiveOwner(db)
	node := f.Object.Status.Nodes["one"]
	entry := runlog.ContainerLog{NodeID: node.ID, Step: "build", PodUID: string(pod.UID), PodName: pod.Name, Namespace: pod.Namespace, Container: "main", Main: true}
	prefix := "original failure\n"
	compositionOK(t, logs.Assist(t.Context(), b.RunID, entry, runlog.AssistCapture{Source: io.NopCloser(strings.NewReader(prefix)), Sequence: 1, Banner: "##### Oberth assist cycle 1 (operator operator) #####\nresuming step\n"}))
	current, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: current.ID, Revision: current.Revision, Status: stepmodel.RunPassed}))
	ctx, cancel := testwait.Collection(t)
	defer cancel()
	collected := false
	native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
	config := argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: assistLogPods{Pods: &fake.Pods{Object: pod}, body: prefix + "rerun output\n"}, Cache: &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{pod}}, Now: compositionClock}
	executor := newTestExecutor(t, config)
	config.Cache.(*fake.Cache).Changed(b.Workflow.Name)
	_ = executor.Run(ctx)
	body, meta, err := logs.Read(t.Context(), b.RunID, runlog.ReadRequest{Selector: runlog.Selector{Step: "build"}, Filter: runlog.Filter{Limit: 100}})
	if err != nil || !collected || !strings.Contains(string(body), "resuming step\nrerun output\n##### Oberth step exited 0\n") || len(meta.AssistLines) == 0 {
		t.Fatal("collection lost step attribution or final exit", collected, string(body), meta, err)
	}
}

// Acceptance and dispatch readiness read the cycle; retention returns its own cycle.
type assistRuns = argojob.Runs

type singleBannerRead struct {
	assistRuns
	cycleReads, bannerReads int
}

func (r *singleBannerRead) AssistCycle(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, error) {
	r.cycleReads++
	return r.assistRuns.AssistCycle(ctx, q)
}
func (r *singleBannerRead) AssistBanner(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, string, error) {
	r.bannerReads++
	return r.assistRuns.AssistBanner(ctx, q)
}
