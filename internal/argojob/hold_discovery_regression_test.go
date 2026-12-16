package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kexec "k8s.io/client-go/util/exec"
)

func TestLiveHoldDoesNotRequireReadyProbe(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	f.pods.ExecFunc = actionableTransport(f, 1)
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	f.request.Hold = checkListedHold(t, rows, "")
	execActionableHold(t, f, e)
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("probe lag prevented in-place resume", f.dispatches, f.pods.Deletes)
	}
}

func TestHoldStatusReturnsTransportFailures(t *testing.T) {
	for _, cause := range []error{
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "held", errors.New("RBAC denied")),
		apierrors.NewUnauthorized("credentials rejected"),
		errors.New("stream unavailable"),
	} {
		t.Run(cause.Error(), func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return cause }
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if len(rows) != 1 || !rows[0].AvailabilityUnknown || rows[0].Actionable {
				t.Fatal("helper transport failure did not mark its Pod unknown", rows, err)
			}
			err = e.HoldResume(t.Context(), f.request)
			checkHoldStatusFailure(t, err, cause)
			p := publicerr.Classify(err)
			if apierrors.IsForbidden(cause) || apierrors.IsUnauthorized(cause) {
				if p.Reason() != "Hold status access denied" || p.Detail != "" || p.Remedy() != "Ask the operator to restore pods/exec access in the run namespace, then list holds again." {
					t.Fatal("cluster access failure lost operator guidance", p)
				}
			}
			if f.writes != 0 || f.dispatches != 0 {
				t.Fatal("helper failure lost its cause or crossed acceptance", err)
			}
		})
	}
}

func checkHoldStatusFailure(t *testing.T, err, cause error) {
	t.Helper()
	if !errors.Is(err, cause) || publicerr.Classify(err).Code() != publicerr.Unavailable {
		t.Fatal("hold status failure lost its cause or public classification", err)
	}
}

func TestSiblingHoldStatusFailureKeepsHealthyHold(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	cause := errors.New("helper unavailable")
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod == second.PodName {
			return cause
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	checkListedHold(t, rows, "")
	f.pods.ExecFunc = siblingInspectionTransport(f.pods.ExecFunc)
	execActionableHold(t, f, e)
	err = e.HoldResume(t.Context(), f.request)
	if err != nil {
		t.Fatal("unreadable sibling prevented a live resume", err)
	}
	if f.writes != 1 || f.dispatches != 1 {
		t.Fatal("sibling transport failure blocked explicit resume", f.writes, f.dispatches)
	}
}

func TestHoldObserverDoesNotRequireReadyProbe(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	observed := false
	f.config.Reporter.(*reportSpy).HeldFunc = func(_ context.Context, h model.HeldNotice) error {
		observed = h.PodUID == f.request.Hold.PodUID && h.Generation == 1
		cancel()
		return nil
	}
	err := newTestExecutor(t, f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || !observed || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("probe lag hid the hold notice or started work", observed, err)
	}
}

func TestRunningArmedCommandIsNotAnUnknownHold(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	calls := 0
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, _ = fmt.Fprintln(q.Err, `oberth-hold: {"t":"closed","reason":"hold owner unavailable","remedy":"Abandon the hold."}`)
		calls++
		return kexec.CodeExitError{Err: errors.New("hold closed before failure"), Code: 122}
	}
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	if err != nil || len(rows) != 0 || calls != 1 {
		t.Fatal("running command was not checked or was advertised as a hold", rows, err, calls)
	}
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	rows, err = e.LiveHolds(t.Context(), r)
	if err != nil || len(rows) != 0 || calls != 2 {
		t.Fatal("completed startup probe did not remove the passive hold row", rows, err, calls)
	}
}

func TestHoldHistoryDiscoveryDoesNotRequireReadyProbe(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	f.pods.ExecFunc = actionableTransport(f, 1)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.RunID = ""
	// The history projection must pass the candidate filter before loading admission.
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	checkListedHold(t, rows, "")
}
