package argojob_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSavedPassingResumeWinsAfterPodDeletion(t *testing.T) {
	f := openNativeLossFixture(t, true)
	r, err := f.db.Run(t.Context(), f.id)
	compositionOK(t, err)
	n := f.workflow.Status.Nodes[f.workflow.Name]
	compositionOK(t, f.db.Assist(t.Context(), stateport.Action{Actor: requestForProgress().Actor.Identity}, stateport.HoldAction{
		RunID: f.id, Revision: r.Revision, NodeID: n.ID, PodUID: string(f.pod.UID), Kind: "cycle",
		Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: string(f.workflow.UID), Generation: 1},
	}))
	f.end(t, "deleted before Argo")
	n = f.workflow.Status.Nodes[n.ID]
	n.Phase, n.Message = wf.NodeSucceeded, ""
	body := fmt.Sprintf(`{"pod_uid":%q,"generation":1,"original_exit":1,"outcome":"passed","result":{"generation":1,"operation_id":"cycle-1","outcome":"passed"}}`, f.pod.UID)
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(body)}}}
	f.workflow.Status.Nodes[n.ID] = n
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)
	ends := f.holdEnds(t)
	if len(ends) != 1 || ends[0].Outcome != stepmodel.HoldResumedPassed || ends[0].PodUID != string(f.pod.UID) || ends[0].Generation != 1 {
		t.Fatal("saved receipt did not end the exact resumed hold with a pass", ends)
	}
}

func TestPodLossAfterUnconfirmedResumeNotifiesBothIdentities(t *testing.T) {
	f := openNativeLossFixture(t, true)
	r, err := f.db.Run(t.Context(), f.id)
	compositionOK(t, err)
	// The resume intent was durable, and no dispatch answer was committed.
	compositionOK(t, f.db.Assist(t.Context(), stateport.Action{Actor: requestForProgress().Actor.Identity}, stateport.HoldAction{
		RunID: f.id, Revision: r.Revision, NodeID: f.workflow.Name, PodUID: string(f.pod.UID), Kind: "cycle",
		Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: string(f.workflow.UID), Generation: 1},
	}))
	f.end(t, "deleted before Argo")
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)

	svc := f.service(t)
	owner := apicontract.Caller{Actor: requestForProgress().Actor}
	other := owner
	other.Actor.Identity = "another-helper"
	for _, c := range []apicontract.Caller{owner, other} {
		call, err := svc.PrepareRunWait(t.Context(), c, apicontract.RunWaitArgs{ID: f.id, Until: "held", TimeoutS: 1})
		out, err := readLossView(t, call, err)
		compositionOK(t, err)
		if len(out.HoldEnds) != 1 || out.HoldEnds[0].Reason != stepmodel.HoldLossPodGone {
			t.Fatalf("%s missed the loss: %+v", c.Actor.Identity, out)
		}
	}
}

func TestPodLossRetainsSettledExitAndExplainsStepEvidence(t *testing.T) {
	f := openNativeLossFixture(t, true)
	f.end(t, "exit 137 without a signal")
	n := f.workflow.Status.Nodes[f.workflow.Name]
	f.receipt(&n, "", "")
	f.workflow.Status.Nodes[n.ID] = n
	f.terminate(1, "Error")
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)
	f.assertNoEnd(t)
	f.assertAuthoredExit(t)

	f.now = f.now.Add(time.Minute)
	f.config.Cache.(*nativefake.Cache).PodObjects, f.config.Pods.(*nativefake.Pods).Object = nil, nil
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)

	ends := f.holdEnds(t)
	if len(ends) != 1 || ends[0].Reason != stepmodel.HoldLossPodGone {
		t.Fatal(ends)
	}
	body, err := json.Marshal(ends[0])
	compositionOK(t, err)
	var facts struct {
		ExitCode *int `json:"exit_code"`
	}
	compositionOK(t, json.Unmarshal(body, &facts))
	if facts.ExitCode == nil || *facts.ExitCode != 1 {
		t.Errorf("loss receipt omitted the settled command exit: %s", body)
	}
	call, err := f.service(t).PrepareRunGet(t.Context(), apicontract.Caller{Actor: requestForProgress().Actor}, apicontract.RunGetArgs{ID: f.id, View: "full"})
	run, err := readLossView(t, call, err)
	compositionOK(t, err)
	if len(run.AssistCycles) != 1 || run.AssistCycles[0].Exit == nil || *run.AssistCycles[0].Exit != 1 {
		t.Error("cycle omitted the settled command exit:", run.AssistCycles)
	}
	f.assertAuthoredExit(t)
	steps, err := f.db.Steps(t.Context(), f.id)
	compositionOK(t, err)
	if len(steps) != 1 || !strings.Contains(steps[0].Detail, "hold ended: pod gone") || strings.Contains(steps[0].Detail, "hold ended: interrupted") {
		t.Fatal("step evidence omitted the observed cause:", steps)
	}
}
