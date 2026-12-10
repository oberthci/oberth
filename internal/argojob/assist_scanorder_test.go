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
	for _, tc := range []scanOrderCase{
		{name: "conflicting edit", conflict: true, scanFails: true, want: "patch conflicts with earlier fix"},
		{name: "independent scan failure", scanFails: true, want: "hold scan unavailable; retry resume", wantScans: 1},
		{name: "unavailable preview", conflict: true, previewUnavailable: true, scanFails: true, want: "hold scan unavailable; retry resume", wantScans: 1},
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
			checkScanOrderAnswer(t, tc, err, scans)
			after, err := f.runs.Run(t.Context(), b.RunID)
			if err != nil {
				t.Fatal(err)
			}
			checkScanOrderPatch(t, before.Assistance.Patch, after.Assistance.Patch, tc.want != "")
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
	value, failure := p.value(ctx, q)
	if failure != nil {
		err := publicerr.Classify(failure)
		frame.Type, frame.Reason, frame.Detail = "refused", err.Reason(), err.Detail
	} else if value != nil {
		if err := json.NewEncoder(q.Out).Encode(value); err != nil {
			return err
		}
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

type scanOrderCase struct {
	name                                                      string
	conflict, previewUnavailable, changedAtCapture, scanFails bool
	want                                                      string
	wantScans                                                 int
}

func checkScanOrderAnswer(t *testing.T, tc scanOrderCase, err error, scans int) {
	t.Helper()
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
}
func checkScanOrderPatch(t *testing.T, before, after model.AssistPatch, refused bool) {
	t.Helper()
	if refused && !reflect.DeepEqual(before, after) {
		t.Fatal("refusal changed accepted patch")
	}
	if !refused && after.Version != 2 {
		t.Fatal("successful capture was not sealed", after)
	}
}

func (p *scanOrderPods) value(ctx context.Context, q ExecRequest) (any, error) {
	switch op := q.Command[1]; op {
	case "capture":
		if p.quiesce != nil {
			if err := p.quiesce(ctx); err != nil {
				return nil, err
			}
		}
		if p.captureOverride.Changes != nil {
			return p.captureOverride, nil
		}
		return p.captures[q.Pod], nil
	case "preview":
		if p.previewUnavailable {
			return nil, assistpatch.CaptureUnavailable()
		}
		return p.captures[q.Pod], nil
	case "unseal":
		return nil, nil
	default:
		return nil, fmt.Errorf("unexpected operation %s", op)
	}
}

func TestAssistConflictPreflightAfterRevertedPatch(t *testing.T) {
	f, transport, b := scanOrderHolds(t, true)
	// The accepted fix was subsequently reverted, but this sibling received it
	// before holding. Its next edit must conflict with the now-original tree.
	previous := assistpatch.File{Data: []byte("a fix\n")}.Stamp()
	capture := transport.captures[b.PodName]
	change := capture.Changes["a"]
	change.Before = previous
	capture.Changes["a"] = change
	capture.Delivered = map[string]assistpatch.Stamp{"a": previous}
	transport.captures[b.PodName] = capture
	reverted, err := assistpatch.Empty().Fold(2, assistpatch.Capture{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = f.e.patches.With(t.Context(), b.RunID, func(s *assistpatch.State, _ bool) error { *s = reverted; return nil })
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), b.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Assistance.Patch = reverted.Metadata
	f.runs.SeedRun(r)
	transport.ops = nil
	transport.quiesce = func(context.Context) error {
		return holdProcessFailure("hold scan unavailable; retry resume", "forced procfs read failure")
	}
	err = f.fold(t, b)
	if err == nil || publicerr.Classify(err).Reason() != "patch conflicts with earlier fix" || !reflect.DeepEqual(transport.ops, []string{"preview"}) {
		t.Fatal("empty overlay hid a stale-preimage conflict", err, transport.ops)
	}
}
