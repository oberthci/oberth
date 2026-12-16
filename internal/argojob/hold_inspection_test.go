package argojob_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestHoldDefaultInspectionWithoutSourceLocator(t *testing.T) {
	for _, mode := range []admissioncontract.Mode{admissioncontract.ModeInspect, admissioncontract.ModeSubmit} {
		for _, locator := range []string{"", "active-run"} {
			t.Run(string(mode)+"/"+locator, func(t *testing.T) {
				checkHoldDefaultInspection(t, mode, locator)
			})
		}
	}
}

func checkHoldDefaultInspection(t *testing.T, mode admissioncontract.Mode, locator string) {
	t.Helper()
	w := timingIsolationWorkflow("source")
	raw, err := json.Marshal(w)
	compositionOK(t, err)
	r := armingRequest(t, raw)
	r.Mode, r.RunID = mode, locator
	e := newTestExecutor(t, argojob.Config{SecretStore: secretDelivery(), Accounts: fake.Accounts{Names: map[string]string{r.IdentityRequest.PipelineAccount: "pipeline-uid"}}, Pods: &fake.Pods{}})
	hooks := e.Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile, Assist: true, AssistOptional: true, HelperImage: secretHelperTestImage})
	hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		return sourcecontract.Binding{Descriptor: d, RepositoryID: 1, Revision: r.SourceReceipt.Revision}, nil
	}
	prepared, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, hooks)
	if mode == admissioncontract.ModeSubmit && locator == "" {
		if err == nil {
			t.Fatal("submission without a run admitted")
		}
		return
	}
	compositionOK(t, err)
	v := prepared.View()
	if len(v.Plan.Entries) != 1 || !v.Plan.Entries[0].HoldEligible || v.Plan.Entries[0].HoldArmed != (locator != "") {
		t.Fatal("inspection and active-run arming were not separated", v.Plan)
	}
	if !reflect.DeepEqual(w.Spec.Templates[0].Inputs, v.Workflow.Spec.Templates[0].Inputs) {
		t.Fatal("inspection changed authored source declaration")
	}
	if locator == "" {
		assertUnarmedSourceInspection(t, v)
	}
}

func assertUnarmedSourceInspection(t *testing.T, v admissioncontract.PreparedView) {
	t.Helper()
	parameter := v.Workflow.Spec.Arguments.GetParameterByName("oberth-source")
	if parameter == nil || parameter.Value == nil || parameter.Value.String() != "" || strings.Contains(strings.Join(v.Workflow.Spec.Templates[0].Container.Command, " "), "oberth-hold") {
		t.Fatal("inspection invented a source locator or installed a hold")
	}
}
