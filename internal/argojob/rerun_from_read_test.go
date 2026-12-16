package argojob_test

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	core "k8s.io/api/core/v1"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
)

func TestRerunFromOffersUsePublishedHoldWithoutClusterReads(t *testing.T) {
	f := upstreamResumeFixture(t)
	native := f.config.Workflows.(*fake.Workflows)
	w := native.Object
	w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "plain", Container: &core.Container{Image: "fixture:1"}})
	for i := range w.Spec.Templates[0].DAG.Tasks {
		task := &w.Spec.Templates[0].DAG.Tasks[i]
		if task.Name == "gen" || task.Name == "build" {
			task.Inline = nil
			task.Template = "plain"
			n := w.Status.Nodes[task.Name]
			n.TemplateName = "plain"
			w.Status.Nodes[task.Name] = n
		}
	}
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Workflow.Spec = w.Spec
	sealed, err := admissioncontract.Seal(r.Admission)
	compositionOK(t, err)
	r.Admission = sealed.View()
	owner.SeedRun(r)
	f.request.Binding.Identity, f.request.Binding.SpecSHA256 = r.Admission.Digest, r.Admission.SpecDigest
	w.Annotations[nativebinding.AdmissionAnnotation] = r.Admission.Digest
	w.Annotations[nativebinding.IdentityAnnotation] = r.Admission.SpecDigest
	f.pods.ExecFunc = actionableTransport(f, 1)
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err = f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	gets := native.Gets
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { t.Fatal("page read executed in a Pod"); return nil }
	for range 2 {
		rows, err := e.LiveHolds(t.Context(), r)
		compositionOK(t, err)
		if len(rows) != 1 || !rows[0].RerunFrom["gen"] || !rows[0].RerunFrom["build"] || rows[0].RerunFrom["held"] {
			t.Fatal("published upstream choices missing", rows)
		}
		rows[0].RerunFrom["gen"] = false
	}
	if native.Gets != gets {
		t.Fatal("page read fetched Workflow", gets, native.Gets)
	}
}
