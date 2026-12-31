package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestEffectiveTemplateHookOnlyDuringOfflineInspection(t *testing.T) {
	for _, tc := range []struct {
		mode    admissioncontract.Mode
		offline bool
		want    int
	}{
		{admissioncontract.ModeSubmit, false, 0},
		{admissioncontract.ModeInspect, false, 0},
		{admissioncontract.ModeInspect, true, 1},
	} {
		w := simpleWorkflow()
		r := requestFor(t, w)
		r.Mode, r.IdentityRequest.Mode = tc.mode, tc.mode
		hooks := identityHooks()
		hooks.OfflineValidation = tc.offline
		calls := 0
		hooks.InspectTemplate = func(template wf.Template) {
			calls++
			template.Container.Image = "changed"
		}
		got, err := Prepare(t.Context(), r, Policy{}, hooks)
		if err != nil || calls != tc.want {
			t.Fatal("wrong template visibility", tc, calls, err)
		}
		if got.View().Workflow.Spec.Templates[0].Container.Image != w.Spec.Templates[0].Container.Image {
			t.Fatal("inspection changed the sealed workflow")
		}
	}
}
