package app_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func rv2Restart(t *testing.T, f *fixture) (stateport.Run, error) {
	t.Helper()
	s, err := app.New(f.d)
	landedOK(t, err)
	defer s.Close(context.Background())
	recovery := s.Recover(t.Context())
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	return row, recovery
}

func TestFirstAttemptAtStartupPreservesCreateDisposition(t *testing.T) {
	for _, name := range []string{"known-webhook", "batch-internal", "batch-503"} {
		t.Run(name, func(t *testing.T) { checkFirstStartupCreateDisposition(t, name) })
	}
}

func checkFirstStartupCreateDisposition(t *testing.T, name string) {
	t.Helper()
	f, s, n := failedCreateFixture(t)
	accepted(t, f, mustAdmit(t, s, f))
	landedOK(t, s.Close(t.Context()))
	switch name {
	case "batch-internal":
		n.CreateError = apierrors.NewInternalError(errors.New("webhook has no endpoints"))
	case "batch-503":
		n.CreateError = apierrors.NewServiceUnavailable("API cannot accept creation")
	}
	cause := n.CreateError.Error()
	row, err := rv2Restart(t, f)
	t.Logf("first startup err=%v posts=%d gets=%d status=%s reason=%q detail=%q want-cause=%q findings=%+v", err, n.Posts, n.Gets, row.Status, row.DisplayReason, row.Detail, cause, row.Findings)
	if err != nil || row.Status != stepmodel.RunFailed || row.DisplayReason != stateport.ReasonCreateRefused || row.FinishedAt == nil || !strings.Contains(row.Detail, cause) || n.Posts != 1 {
		t.Error("startup did not finish with original refusal")
	}
	n.CreateError = nil
	after, err := rv2Restart(t, f)
	t.Logf("second startup err=%v posts=%d gets=%d status=%s uid=%q", err, n.Posts, n.Gets, after.Status, after.Origin.WorkflowUID)
	if err != nil || n.Posts != 1 || after.Status != stepmodel.RunFailed {
		t.Error("confirmed refusal did not remain terminal")
	}
}

func TestFirstStartupLostReplyRemainsAdoptable(t *testing.T) {
	f, s, _ := failedCreateFixture(t)
	accepted(t, f, mustAdmit(t, s, f))
	landedOK(t, s.Close(t.Context()))
	rt := &rvTransport{mode: "late"}
	client := argojob.WorkflowClient{Client: newRVClient(t, rt).ArgoprojV1alpha1(), Namespace: "runs"}
	f.d.Native = newTestExecutor(t, argojob.Config{Workflows: client, Runs: f.runs.Store, Progress: f.runs.Store, Now: landedClock})
	row, err := rv2Restart(t, f)
	t.Logf("after 502 err=%v posts=%d gets=%d status=%s reason=%q detail=%q", err, rt.posts, rt.gets, row.Status, row.DisplayReason, row.Detail)
	if err == nil {
		t.Error("startup hid an unresolved create")
	}
	if row.Status == stepmodel.RunFailed {
		t.Error("missing read was treated as refusal")
	}
	for range 2 {
		unresolved, recoveryErr := rv2Restart(t, f)
		if recoveryErr == nil || unresolved.Status == stepmodel.RunFailed || rt.posts != 1 {
			t.Fatal("late workflow lost eligibility", unresolved, recoveryErr, rt.posts)
		}
	}
	rt.visible = true
	after, err := rv2Restart(t, f)
	t.Logf("after visibility err=%v posts=%d gets=%d status=%s uid=%q", err, rt.posts, rt.gets, after.Status, after.Origin.WorkflowUID)
	if rt.posts != 1 || rt.gets != 5 || after.Origin.WorkflowUID != "late-uid" || after.Status == stepmodel.RunFailed {
		t.Error("first dispatch at startup orphaned the matching Workflow")
	}
}

func TestRefusedCreateSurvivesFailedTerminalWrite(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	cause := errors.New("one failed terminal write")
	f.runs.BeforeFail = func(context.Context, string) error { return cause }
	r := f.gate(t, s)
	out, err := s.Deliver(t.Context(), r)
	if !errors.Is(err, cause) {
		t.Fatal(err)
	}
	t.Logf("delivery err=%v state=%s lines=%q", err, out.Outcomes[0].State, out.Lines())
	landedOK(t, s.Close(t.Context()))
	f.runs.BeforeFail = nil
	n.CreateError = nil
	for i := 1; i <= 2; i++ {
		row, err := rv2Restart(t, f)
		t.Logf("restart=%d err=%v posts=%d gets=%d status=%s name=%q uid=%q detail=%q", i, err, n.Posts, n.Gets, row.Status, row.Origin.WorkflowName, row.Origin.WorkflowUID, row.Detail)
		if err != nil || n.Posts != 1 || row.Status != stepmodel.RunFailed || row.DisplayReason != stateport.ReasonCreateRefused || row.Detail != "Internal error occurred: failed calling webhook fixture-webhook: no endpoints available" || n.Gets != 0 {
			t.Error("known refusal stranded after storage recovered")
		}
	}
}

// Both entry points consume the same native disposition through the real REST adapter.
func TestNativeCreateDispositionAgreesOnPushAndStartup(t *testing.T) {
	for _, mode := range []string{"batch-webhook", "batch-unavailable", "unknown"} {
		for _, startup := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/startup=%t", mode, startup), func(t *testing.T) { checkNativeCreateDisposition(t, mode, startup) })
		}
	}
}

func checkNativeCreateDisposition(t *testing.T, mode string, startup bool) {
	t.Helper()
	f, setup, _ := failedCreateFixture(t)
	rt := &rvTransport{mode: mode}
	client := argojob.WorkflowClient{Client: newRVClient(t, rt).ArgoprojV1alpha1(), Namespace: "runs"}
	pipeline, err := identityname.Name(identityname.Key{Repository: request().Repository}, identityname.PipelineCI)
	landedOK(t, err)
	executor := newTestExecutor(t, argojob.Config{Workflows: client, Runs: f.runs.Store, Accounts: nativefake.Accounts{Names: map[string]string{pipeline: "pipeline-uid"}}})
	counted := &countedCreateNative{Native: executor}
	f.d.Native = counted
	if startup {
		accepted(t, f, mustAdmit(t, setup, f))
	}
	landedOK(t, setup.Close(t.Context()))
	s, err := app.New(f.d)
	landedOK(t, err)
	if startup {
		err = s.Recover(t.Context())
	} else {
		_, err = s.Deliver(t.Context(), f.gate(t, s))
	}
	if startup && mode == "unknown" {
		if err == nil {
			t.Fatal("unknown dispatch hidden")
		}
	} else {
		landedOK(t, err)
	}
	landedOK(t, s.Close(t.Context()))
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	checkCreateDispositionRow(t, row, mode)
	checkCreateDispositionRestarts(t, f, mode)
	wantReads := 0
	if startup {
		wantReads++
	}
	if mode == "unknown" {
		wantReads += 3
	} // One post-error read, then one per restart.
	if counted.creates != 1 || rt.posts != 1 || rt.gets != wantReads {
		t.Fatal("create or disposition reads changed", counted.creates, rt.posts, rt.gets, wantReads)
	}
}

func checkCreateDispositionRow(t *testing.T, row stateport.Run, mode string) {
	t.Helper()
	if (row.Status == stepmodel.RunFailed) != (mode != "unknown") || row.Origin.WorkflowCreateResult.Detail == "" {
		t.Fatal("native disposition lost", row)
	}
	if mode != "unknown" && row.Detail != row.Origin.WorkflowCreateResult.Detail {
		t.Fatal("POST detail was replaced", row.Detail)
	}
	if mode == "unknown" && !strings.Contains(row.Origin.WorkflowCreateResult.Detail, "cluster unavailable") {
		t.Fatal(row.Origin.WorkflowCreateResult)
	}
}

func checkCreateDispositionRestarts(t *testing.T, f *fixture, mode string) {
	t.Helper()
	for range 2 {
		_, err := rv2Restart(t, f)
		if mode != "unknown" {
			landedOK(t, err)
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "cluster unavailable") || strings.Contains(err.Error(), "Push a new commit") {
			t.Fatal("unsafe or lost diagnostic", err)
		}
	}
}

type countedCreateNative struct {
	app.Native
	creates int
}

func (n *countedCreateNative) Create(ctx context.Context, p *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
	n.creates++
	return n.Native.Create(ctx, p)
}

func TestUnknownCreateRetainsOriginalDiagnosticAcrossReadOutage(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	n.CreateError = errors.New("cluster unavailable")
	original := n.CreateError.Error()
	_, err := s.Deliver(t.Context(), f.gate(t, s))
	landedOK(t, err)
	landedOK(t, s.Close(t.Context()))
	n.CreateError = nil
	readErr := errors.New("cannot inspect Workflow")
	n.GetError = readErr
	_, err = rv2Restart(t, f)
	if !errors.Is(err, readErr) || !strings.Contains(err.Error(), original) || n.Posts != 1 || n.Gets != 2 {
		t.Fatal("lookup replaced original POST evidence", err, n.Posts, n.Gets)
	}
}
