package argojob

import (
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestHoldRecordHelperExpiryClock(t *testing.T) {
	for _, reason := range []string{"notice window", "assist window", "native deadline", "4h hold cap"} {
		t.Run(reason, func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			duration := 5 * time.Minute
			if reason != "notice window" {
				o.pickedUp = true
				o.deadline = clock.Now().Add(30 * time.Minute)
				duration = 30 * time.Minute
			}
			if reason == "native deadline" {
				o.nativeDeadline = clock.Now().Add(time.Minute)
				duration = time.Minute
			}
			if reason == "4h hold cap" {
				o.deadline = clock.Now().Add(5 * time.Hour)
				duration = 4 * time.Hour
			}
			clock.advance(duration)
			if !o.expire() {
				t.Fatal("clock did not expire")
			}
			o.saveResult()
			receipt, _ := readSavedHoldReceipt(t, o)
			if receipt.Reason != reason {
				t.Fatalf("reason=%q want=%q", receipt.Reason, reason)
			}
		})
	}
}

func TestHoldRecordFiveDeadlineReceipts(t *testing.T) {
	for i := range 5 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
			w := &wf.Workflow{Spec: wf.WorkflowSpec{ActiveDeadlineSeconds: new(int64(5400)), Templates: []wf.Template{{Name: "build", Outputs: wf.Outputs{Parameters: []wf.Parameter{{Name: "receipt", ValueFrom: &wf.ValueFrom{Path: holdResultPath}}}}}}}}
			w.Status.StartedAt = meta.NewTime(at)
			w.Status.Message = "workflow deadline exceeded"
			n := wf.NodeStatus{ID: "node", TemplateName: "build", Phase: wf.NodeFailed, FinishedAt: meta.NewTime(at.Add(90 * time.Minute)), Outputs: &wf.Outputs{Parameters: []wf.Parameter{{Name: "receipt", Value: wf.AnyStringPtr(`{"pod_uid":"pod","generation":1,"original_exit":2,"reason":"signal: terminated"}`)}}}}
			p := &core.Pod{ObjectMeta: meta.ObjectMeta{UID: "pod"}}
			if i < 2 {
				p.Status.Reason = "DeadlineExceeded"
			}
			if i == 2 {
				n.Message = "Step exceeded its deadline"
			}
			if i == 3 {
				n.Message = "timeout"
			}
			h := model.LiveHold{}
			readHoldResult(w, n, p, &h)
			ending := holdEnding(projectionInput{w: w}, n, p, "signal: terminated")
			if h.State != "expired" || h.ClockReason != "native deadline" || ending != h.ClockReason {
				t.Fatal(h, ending)
			}
		})
	}
}

func TestHoldRecordPatchAttributedToCurrentActor(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("repair input\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx := stateport.WithHoldParticipant(t.Context(), model.HoldParticipant{Actor: "repairer", Label: "helper", Host: "box", Session: "one"})
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	if err := f.e.foldHeldPatch(ctx, HoldResumeRequest{Binding: f.binding, Hold: h}, w); err != nil {
		t.Fatal(err)
	}
	people, err := f.runs.HoldParticipants(t.Context(), stateport.HoldAction{RunID: h.RunID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: f.binding.Workflow.UID, Generation: h.Generation}})
	if err != nil || len(people) != 1 || people[0].Actor != "repairer" || !people[0].Actions["patched"].Equal(f.e.config.Now()) {
		t.Fatal(people, err)
	}
}

func TestHoldRecordCancellationAtNativeDeadline(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	o.nativeDeadline = clock.Now().Add(time.Minute)
	clock.advance(time.Minute)
	o.end(syscall.SIGTERM, "context deadline exceeded")
	o.saveResult()
	result, _ := readSavedHoldReceipt(t, o)
	if result.Reason != "native deadline" || result.Outcome != "expired" {
		t.Fatal(result)
	}
}

func TestHoldRecordNativeDeadlineWinsClockTie(t *testing.T) {
	for _, duration := range []time.Duration{5 * time.Minute, 4 * time.Hour} {
		t.Run(duration.String(), func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			o.deadline = clock.Now().Add(duration)
			o.nativeDeadline = o.deadline
			clock.advance(duration)
			if !o.expire() {
				t.Fatal("clock did not expire")
			}
			if result := o.terminalResultLocked(); result.Reason != "native deadline" {
				t.Fatal(result)
			}
		})
	}
}
