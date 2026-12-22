package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	kexec "k8s.io/client-go/util/exec"
)

func TestHoldReadActionAgreement(t *testing.T) {
	for _, state := range []string{"held", "running sibling", "malformed sibling", "closed sibling", "transport sibling", "starting", "expired hold", "changed spec", "secret step", "result consumed", "missing receipt", "terminal run", "unknown", "rerunning", "closed"} {
		for _, action := range []string{"exec", "resume"} {
			t.Run(state+"/"+action, func(t *testing.T) { checkHoldReadActionAgreement(t, state, action) })
		}
	}
}

func checkHoldReadActionAgreement(t *testing.T, state, action string) {
	t.Helper()
	f := holdAgreementFixture(t, state)
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	fresh, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	h := holdAgreementRow(rows, f.request.Hold.NodeID)
	if h.Generation == 0 && state != "unknown" && state != "rerunning" && state != "closed" {
		t.Fatal("selected hold missing", rows)
	}
	if h.Actionable != holdAgreementRow(fresh, f.request.Hold.NodeID).Actionable {
		t.Fatal("observed and fresh reads disagree", h, fresh)
	}
	if h.Generation > 0 {
		f.request.Hold = h
	}
	accepted := false
	// Reads offer a hold before a secret step; this caller may push to the ref.
	f.request.SecretPush = func(context.Context) error { return nil }
	if action == "exec" {
		_, err = e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"true"}, BeforeExec: func(context.Context) error { accepted = true; return nil }, SecretPush: f.request.SecretPush})
	} else {
		err = e.HoldResume(t.Context(), f.request)
		accepted = f.writes > 0
	}
	ready := h.Actionable
	if action == "exec" {
		switch state {
		case "malformed sibling", "closed sibling", "missing receipt":
			ready = true
		}
	}
	if ready != (err == nil) || accepted != ready {
		t.Fatalf("action=%s ready=%t, accepted=%t, action error=%v; hold=%+v", action, ready, accepted, err, h)
	}
}

// The notice wakes a waiter, whose next call lists the hold it was told about.
func TestHoldNoticeFindsItsHoldListed(t *testing.T) {
	f := holdAgreementFixture(t, "held")
	var e *argojob.Executor
	told := 0
	f.config.Reporter.(*reportSpy).HeldFunc = func(ctx context.Context, notice model.HeldNotice) error {
		told++
		r, err := f.config.Runs.Run(ctx, notice.RunID)
		compositionOK(t, err)
		rows, err := e.LiveHolds(ctx, r)
		compositionOK(t, err)
		if h := holdAgreementRow(rows, notice.NodeID); h.Generation != notice.Generation || !h.Actionable || !notice.Actionable {
			t.Error("notice came before its hold was listed", notice, rows)
		}
		return nil
	}
	e = newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if told != 2 {
		t.Fatal("the two held siblings need one notice each", told)
	}
}

func holdAgreementRow(rows []model.LiveHold, node string) model.LiveHold {
	for _, row := range rows {
		if row.NodeID == node {
			return row
		}
	}
	return model.LiveHold{}
}

func holdAgreementFixture(t *testing.T, state string) *liveResumeFixture {
	t.Helper()
	f := armedProbeFixture(t, 2)
	f.pods.ExecFunc = actionableTransport(f, 1)
	other := f.config.Pods.(heldSiblings).second
	if state == "running sibling" {
		other.Status.ContainerStatuses = nil
	}
	if state == "starting" {
		w := f.config.Workflows.(*fake.Workflows).Object
		n := w.Status.Nodes[f.request.Hold.NodeID]
		n.Phase = wf.NodePending
		w.Status.Nodes[n.ID] = n
	}
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod == other.Name {
			return holdAgreementSiblingReply(ctx, q, state, transport)
		}
		return transport(ctx, q)
	}
	changeQueuedNativeHold(t, f, state)
	changeHoldEligibility(t.Context(), t, f, state)
	if state == "unknown" || state == "rerunning" || state == "closed" {
		transport := f.pods.ExecFunc
		f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
			if q.Pod == f.request.Hold.PodName {
				return holdAgreementHelperReply(q, f.request.Hold, state)
			}
			return transport(ctx, q)
		}
	}
	return f
}

func holdAgreementSiblingReply(ctx context.Context, q argojob.ExecRequest, state string, transport func(context.Context, argojob.ExecRequest) error) error {
	switch state {
	case "malformed sibling":
		_, err := fmt.Fprint(q.Err, "malformed receipt")
		return err
	case "closed sibling":
		_, err := fmt.Fprint(q.Err, `oberth-hold: {"t":"closed"}`)
		return err
	case "transport sibling":
		return errors.New("sibling transport failed")
	}
	return transport(ctx, q)
}

func holdAgreementHelperReply(q argojob.ExecRequest, h model.LiveHold, state string) error {
	switch state {
	case "unknown":
		return nil
	case "closed":
		return kexec.CodeExitError{Code: 122}
	}
	_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":%q,\"generation\":%d,\"heldSince\":%[3]q,\"offered_at\":%[3]q,\"ttl\":1200,\"remaining_ms\":60000}", state, h.Generation, h.HeldSince.Format("2006-01-02T15:04:05Z07:00"))
	return err
}

func TestHoldActionRefreshesUnknownStatus(t *testing.T) {
	for _, action := range []string{"exec", "resume", "abandon"} {
		t.Run(action, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			f.request.Hold.AvailabilityUnknown = true
			e := newTestExecutor(t, f.config)
			switch action {
			case "exec":
				execActionableHold(t, f, e)
			case "resume":
				compositionOK(t, e.HoldResume(t.Context(), f.request))
			case "abandon":
				compositionOK(t, e.Abandon(t.Context(), f.request.Binding, f.request.Hold))
			}
		})
	}
}

func TestHoldActionsNameChangedState(t *testing.T) {
	for _, change := range []string{"generation", "pod", "missing pod", "rerunning", "closed"} {
		actions := []string{"exec", "resume"}
		if change == "pod" || change == "missing pod" {
			actions = append(actions, "abandon")
		}
		for _, action := range actions {
			t.Run(change+"/"+action, func(t *testing.T) { checkHoldChangedState(t, change, action) })
		}
	}
}

func checkHoldChangedState(t *testing.T, change, action string) {
	t.Helper()
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	h := checkListedHold(t, rows, "")
	f.request.Hold = h
	changeAgreementHold(t, f, change)
	switch action {
	case "exec":
		_, err = e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: h, Command: []string{"true"}, BeforeExec: func(context.Context) error { t.Fatal("changed hold accepted"); return nil }})
	case "resume":
		err = e.HoldResume(t.Context(), f.request)
	case "abandon":
		err = e.Abandon(t.Context(), f.request.Binding, h)
	}
	want := map[string]string{"generation": "hold generation changed", "pod": "hold pod changed", "missing pod": "hold pod disappeared", "rerunning": "hold is rerunning", "closed": "hold is closed"}[change]
	if err == nil || publicerr.Classify(err).Reason() != want || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("refusal lost changed state", want, err, f.writes, f.dispatches)
	}
}

func changeAgreementHold(t *testing.T, f *liveResumeFixture, change string) {
	t.Helper()
	switch change {
	case "pod":
		f.pods.Object.UID = "replacement"
		return
	case "missing pod":
		f.pods.Object = nil
		return
	}
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "status" {
			t.Fatal("changed hold dispatched", q.Command)
		}
		h, state := f.request.Hold, change
		if change == "generation" {
			h.Generation++
			state = "held"
		}
		return holdAgreementHelperReply(q, h, state)
	}
}

func TestHoldAbandonKeepsReleaseScope(t *testing.T) {
	for _, state := range []string{"held", "rerunning", "unknown", "starting", "expired hold", "changed spec", "secret step", "result consumed", "missing receipt", "terminal run"} {
		t.Run(state, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			changeQueuedNativeHold(t, f, state)
			changeHoldEligibility(t.Context(), t, f, state)
			if state == "starting" {
				w := f.config.Workflows.(*fake.Workflows).Object
				n := w.Status.Nodes[f.request.Hold.NodeID]
				n.Phase = wf.NodePending
				w.Status.Nodes[n.ID] = n
			}
			releases := 0
			transport := f.pods.ExecFunc
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if q.Command[1] == "release" {
					releases++
					return actionableTransport(f, 1)(ctx, q)
				}
				if state == "rerunning" || state == "unknown" {
					return holdAgreementHelperReply(q, f.request.Hold, state)
				}
				return transport(ctx, q)
			}
			compositionOK(t, newTestExecutor(t, f.config).Abandon(t.Context(), f.request.Binding, f.request.Hold))
			if releases != 1 || f.writes != 0 || f.dispatches != 0 {
				t.Fatal("release acquired resume restrictions", releases, f.writes, f.dispatches)
			}
		})
	}
}
