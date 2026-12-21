package argojob_test

import (
	"context"
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunPatchTransientHoldKeepsRetryRemedy(t *testing.T) {
	for _, tc := range []struct {
		state, reason, detail string
		change                func(*liveResumeFixture)
	}{
		{"starting", "starting", "native node is Pending", func(f *liveResumeFixture) {
			w := f.config.Workflows.(*fake.Workflows).Object
			n := w.Status.Nodes[f.request.Hold.NodeID]
			n.Phase = wf.NodePending
			w.Status.Nodes[n.ID] = n
		}},
		{"changing", argojob.ReasonResumeStart, "held attempt changed", func(f *liveResumeFixture) {
			f.pods.Object.Status.Phase = core.PodPending
		}},
		{"deleting", argojob.ReasonResumeStart, "Pod is being deleted", func(f *liveResumeFixture) {
			f.pods.Object.DeletionTimestamp = new(meta.NewTime(f.config.Now()))
		}},
	} {
		for _, selected := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/selected=%t", tc.state, selected), func(t *testing.T) {
				f, e := patchNative(t)
				transport := f.pods.ExecFunc
				statusReads := 0
				f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
					if q.Command[1] == "status" {
						statusReads++
						tc.change(f)
					}
					return transport(ctx, q)
				}
				step := ""
				if selected {
					step = f.request.Hold.Step
				}
				page, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: step})
				checkTransientPatchRefusal(t, err, tc.reason, tc.detail)
				if page.Patch != "" || len(page.Metadata.Files) != 0 || f.writes != 0 || f.dispatches != 0 || statusReads != 1 {
					t.Fatal("transient patch read exported or changed execution", page, f.writes, f.dispatches, statusReads)
				}
			})
		}
	}
}

func checkTransientPatchRefusal(t *testing.T, err error, reason, detail string) {
	t.Helper()
	problem := publicerr.Classify(err)
	if err == nil || problem.Code() != publicerr.InvalidTransition || problem.Reason() != reason || problem.Detail != detail || problem.Remedy() != "List holds, then retry with the current pod UID and generation." {
		t.Fatalf("patch read lost transient remedy: %v / %+v", err, problem)
	}
}
