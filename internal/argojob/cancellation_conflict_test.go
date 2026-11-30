package argojob_test

import (
	"strconv"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
)

func TestCancelRechecksQueuedAdmissionAfterNativeConflict(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"started", "terminated", "finished"} {
		t.Run(change, func(t *testing.T) {
			e, f, b := submitted(t)
			f.Object.Status.Phase = wf.WorkflowPending
			f.BeforePatch = func() {
				f.BeforePatch = nil
				f.Object.ResourceVersion = "2"
				switch change {
				case "started":
					f.Object.Status.Phase = wf.WorkflowRunning
					f.Object.Status.Nodes = wf.Nodes{"active": {ID: "active", Type: wf.NodeTypePod, Phase: wf.NodeRunning}}
				case "terminated":
					f.Object.Spec.Shutdown = wf.ShutdownStrategyTerminate
				case "finished":
					f.Object.Status.Phase = wf.WorkflowFailed
				}
			}
			if err := e.Stop(t.Context(), b); err != nil {
				t.Fatal("native progress made queued cancellation fail", err)
			}
			want, patches := wf.ShutdownStrategyStop, 2
			switch change {
			case "terminated":
				want, patches = wf.ShutdownStrategyTerminate, 1
			case "finished":
				want, patches = "", 1
			}
			if f.Object.Spec.Shutdown != want || f.Patches != patches || f.Posts != 1 {
				t.Fatal("conflict lost live cancellation semantics or resubmitted work", change, f.Object.Spec.Shutdown, f.Patches, f.Posts)
			}
		})
	}
}

func TestCancelNativeConflictsAreBoundedAndUnavailable(t *testing.T) {
	t.Parallel()
	e, f, b := submitted(t)
	f.BeforePatch = func() { f.Object.ResourceVersion = strconv.Itoa(f.Patches + 1) }
	err := e.Stop(t.Context(), b)
	if err == nil || !apierrors.IsConflict(err) || publicerr.Classify(err).Code() != publicerr.Unavailable || f.Patches != retry.DefaultRetry.Steps || f.Object.Spec.Shutdown != "" {
		t.Fatal("native conflict escaped the bound, became invariant or changed the Workflow", err, f.Patches)
	}
}
