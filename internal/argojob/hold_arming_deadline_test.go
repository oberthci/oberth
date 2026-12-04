package argojob_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestHoldArmingRefusesPodDeadline(t *testing.T) {
	for _, kind := range []string{"container", "script", "inherited", "workflow", "timeout", "inherited timeout"} {
		for _, seconds := range []int{600, 2400, 86400} {
			w := deadlineHoldWorkflow(kind, seconds)
			p := prepareDeadlineHold(t, w)
			view := p.View()
			entry := view.Plan.Entries[0]
			if entry.HoldEligible || entry.HoldArmed || entry.HoldRefusal != admissioncontract.HoldNativeDeadline || entry.UnarmedReason() != "not armed: has a native deadline" {
				t.Fatalf("%s/%d: unsafe deadline armed without reason: %+v", kind, seconds, entry)
			}
			effective, err := defaults.Template(view.Workflow.Spec.TemplateDefaults, &view.Workflow.Spec.Templates[0])
			compositionOK(t, err)
			authored, err := defaults.Template(w.Spec.TemplateDefaults, &w.Spec.Templates[0])
			compositionOK(t, err)
			if !reflect.DeepEqual([]any{effective.ActiveDeadlineSeconds, effective.Timeout, view.Workflow.Spec.ActiveDeadlineSeconds}, []any{authored.ActiveDeadlineSeconds, authored.Timeout, w.Spec.ActiveDeadlineSeconds}) {
				t.Fatal("hold refusal changed authored deadline")
			}
			if strings.Contains(strings.Join(holdCommand(view.Workflow.Spec.Templates[0]), " "), "oberth-hold") {
				t.Fatal("refused step still wrapped")
			}
		}
	}
	control, _, _ := fixture(t, nativebinding.Preparation{Assist: true, HoldTTL: 20 * time.Minute, HelperImage: "oberth.ci/helper:1"})
	if !control.View().Plan.Entries[0].HoldArmed {
		t.Fatal("unbounded Pod no longer arms")
	}
}

func deadlineHoldWorkflow(kind string, seconds int) *wf.Workflow {
	w := fixtureWorkflow(kind)
	deadline := new(intstr.FromInt(seconds))
	switch kind {
	case "inherited":
		w.Spec.TemplateDefaults = &wf.Template{ActiveDeadlineSeconds: deadline}
	case "workflow":
		w.Spec.ActiveDeadlineSeconds = new(int64(seconds))
	case "timeout":
		w.Spec.Templates[0].Timeout = (time.Duration(seconds) * time.Second).String()
	case "inherited timeout":
		w.Spec.TemplateDefaults = &wf.Template{Timeout: (time.Duration(seconds) * time.Second).String()}
	default:
		w.Spec.Templates[0].ActiveDeadlineSeconds = deadline
	}
	return w
}

func holdCommand(t wf.Template) []string {
	if t.Container != nil {
		return t.Container.Command
	}
	return t.Script.Command
}

func prepareDeadlineHold(t *testing.T, w *wf.Workflow) *admissioncontract.PreparedAdmission {
	t.Helper()
	document, err := json.Marshal(w)
	compositionOK(t, err)
	sha, blob := strings.Repeat("a", 40), strings.Repeat("b", 40)
	r := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeSubmit, Repository: "forge/org/repo", RunID: "run-0000000000000001", Ref: "refs/heads/topic", ObjectSHA: sha, CommitSHA: sha, Trigger: model.TriggerBranch, SelectedFile: ".oberth/build.yaml", FileBlob: blob, Document: document,
		SourceReceipt:   sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: "forge/org/repo", Commit: sha}, ObjectSHA: sha, File: ".oberth/build.yaml", Blob: blob, DocumentDigest: sourcecontract.Digest(document)},
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: account(t, identityname.PipelineCI, "")}}
	e := argojob.New(argojob.Config{Accounts: fake.Accounts{Names: map[string]string{r.IdentityRequest.PipelineAccount: "pipeline-uid"}}})
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, e.Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile, Assist: true, HoldTTL: 20 * time.Minute, HelperImage: "oberth.ci/helper:1"}))
	compositionOK(t, err)
	return p
}
