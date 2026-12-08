package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistParallelConflictPrecedesProcessScan(t *testing.T) {
	for _, tc := range []struct {
		name                                                      string
		conflict, previewUnavailable, changedAtCapture, scanFails bool
		want                                                      string
		wantScans                                                 int
	}{
		{name: "conflicting edit", conflict: true, scanFails: true, want: "patch conflicts with earlier fix"},
		{name: "independent scan failure", scanFails: true, want: "hold process scan unavailable", wantScans: 1},
		{name: "unavailable preview", conflict: true, previewUnavailable: true, scanFails: true, want: "hold process scan unavailable", wantScans: 1},
		{name: "edit changes after preview", changedAtCapture: true, want: "patch conflicts with earlier fix", wantScans: 1},
		{name: "independent accepted edit", wantScans: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, transport, b := scanOrderHolds(t, tc.conflict)
			before, err := f.runs.Run(t.Context(), b.RunID)
			if err != nil {
				t.Fatal(err)
			}
			scans := 0
			transport.ops = nil
			transport.previewUnavailable = tc.previewUnavailable
			if tc.changedAtCapture {
				transport.captureOverride = assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: assistpatch.File{Data: []byte("C a\n")}.Stamp(), File: assistpatch.File{Data: []byte("late conflicting fix\n")}}}}
			}
			transport.quiesce = func(ctx context.Context) error {
				return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
					scans++
					if tc.scanFails {
						return "", io.ErrUnexpectedEOF
					}
					return "", nil
				})
			}
			err = f.fold(t, b) // The first resume, with no retry.
			reason := ""
			if err != nil {
				reason = publicerr.Classify(err).Reason()
			}
			if reason != tc.want || scans != tc.wantScans {
				t.Fatal("incorrect first answer or scan order", reason, scans, err)
			}
			if tc.scanFails && tc.wantScans > 0 && publicerr.Classify(err).Detail != io.ErrUnexpectedEOF.Error() {
				t.Fatal("real scan failure lost its cause", err)
			}
			after, err := f.runs.Run(t.Context(), b.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && !reflect.DeepEqual(before.Assistance.Patch, after.Assistance.Patch) {
				t.Fatal("refusal changed accepted patch")
			}
			if tc.want == "" && after.Assistance.Patch.Version != 2 {
				t.Fatal("successful capture was not sealed", after.Assistance.Patch)
			}
			if tc.wantScans == 0 && !reflect.DeepEqual(transport.ops, []string{"preview"}) {
				t.Fatal("conflict performed a capture or dispatch", transport.ops)
			}
		})
	}
}

// Exercise the real executor ordering on every host; native-helper coverage is separate.
type scanOrderPods struct {
	Pods
	captures           map[string]assistpatch.Capture
	quiesce            func(context.Context) error
	ops                []string
	previewUnavailable bool
	captureOverride    assistpatch.Capture
}

func (p *scanOrderPods) Exec(ctx context.Context, q ExecRequest) error {
	op := q.Command[1]
	p.ops = append(p.ops, op)
	frame := holdFrame{Type: "exit", Generation: 1, OperationID: "patch-" + op}
	var failure error
	if op == "capture" && p.quiesce != nil {
		failure = p.quiesce(ctx)
	}
	if op == "preview" && p.previewUnavailable {
		failure = assistpatch.CaptureUnavailable()
	}
	if failure != nil {
		err := publicerr.Classify(failure)
		frame.Type, frame.Reason, frame.Detail = "refused", err.Reason(), err.Detail
	} else if op == "capture" || op == "preview" {
		capture := p.captures[q.Pod]
		if op == "capture" && p.captureOverride.Changes != nil {
			capture = p.captureOverride
		}
		if err := json.NewEncoder(q.Out).Encode(capture); err != nil {
			return err
		}
	} else if op != "unseal" {
		return fmt.Errorf("unexpected operation %s", op)
	}

	if _, err := fmt.Fprint(q.Err, "oberth-hold: "); err != nil {
		return err
	}
	return json.NewEncoder(q.Err).Encode(frame)
}

func scanOrderHolds(t *testing.T, conflict bool) (*patchFixture, *scanOrderPods, model.LiveHold) {
	t.Helper()
	f := newPatchFixture(t)
	holds := make([]model.LiveHold, 2)
	transport := &scanOrderPods{Pods: f.pods, captures: map[string]assistpatch.Capture{}}
	f.e.config.Pods = transport
	for i, name := range []string{"a", "b"} {
		h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "patch-run", Step: name, NodeID: name, PodUID: "uid-" + name, Generation: 1}, PodName: name, State: "held"}
		holds[i] = h
		r, err := f.runs.Run(t.Context(), h.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.runs.Assist(t.Context(), stateport.Action{Actor: "fixer"}, stateport.HoldAction{RunID: h.RunID, Revision: r.Revision, Step: name, NodeID: name, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: "native", Generation: 1}}); err != nil {
			t.Fatal(err)
		}
		path := "a"
		if i == 1 && !conflict {
			path = "b"
		}
		transport.captures[name] = assistpatch.Capture{Changes: map[string]assistpatch.Change{path: {Before: assistpatch.File{Data: []byte("C " + path + "\n")}.Stamp(), File: assistpatch.File{Data: []byte(name + " fix\n")}}}}
	}
	a, b := holds[0], holds[1]
	if err := f.fold(t, a); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(transport.ops, []string{"capture"}) {
		t.Fatal("first fix gained a preview", transport.ops)
	}

	return f, transport, b
}
