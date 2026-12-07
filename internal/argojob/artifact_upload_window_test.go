package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	core "k8s.io/api/core/v1"
)

func TestArtifactUploadStartedRefusesFix(t *testing.T) {
	for _, exit := range []int32{0, 7} {
		f := liveResume(t)
		w := fixtureWorkflow("review-inline-dag-script")
		leaf := w.Spec.Templates[0].DAG.Tasks[0].Inline
		leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "input"}}}}
		leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", Path: "/tmp/result", ArtifactLocation: wf.ArtifactLocation{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{Bucket: "results"}, Key: "result"}}}}
		view := prepareDeadlineHold(t, w).View()
		if !view.Plan.Entries[0].HoldArmed {
			t.Fatal("output artifacts prevented holding main", view.Plan)
		}
		owner := f.config.Runs.(*statefake.Runs)
		r, err := owner.Run(t.Context(), f.request.Binding.RunID)
		compositionOK(t, err)
		r.Admission = view
		owner.SeedRun(r)
		f.config.Workflows.(*fake.Workflows).Object.Spec = view.Workflow.Spec
		e := argojob.New(f.config)
		rows, err := e.Holds(t.Context(), f.request.Binding)
		compositionOK(t, err)
		f.request.Hold = checkListedHold(t, rows, "")
		// Argo can still report a Running node/Pod while wait uploads outputs.
		// A previously valid held receipt cannot reopen the terminated main.
		f.pods.Object.Status.ContainerStatuses = []core.ContainerStatus{
			{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: exit}}},
			{Name: "wait", State: core.ContainerState{Running: &core.ContainerStateRunning{}}},
		}
		rows, err = e.Holds(t.Context(), f.request.Binding)
		compositionOK(t, err)
		if len(rows) != 0 {
			t.Fatal("uploading output appeared as a live hold", rows)
		}
		assertHoldActionsRefuse(t, f, e, model.HoldRetryRemedy)
	}
}
