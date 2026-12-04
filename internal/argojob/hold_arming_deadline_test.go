package argojob_test

import (
	"context"
	"encoding/json"
	"os"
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

func TestHoldArmingPreservesNativeDeadlines(t *testing.T) {
	for _, kind := range []string{"container", "script", "inherited", "workflow", "timeout", "inherited timeout"} {
		for _, seconds := range []int{1, 600, 2400, 86400} {
			w := deadlineHoldWorkflow(kind, seconds)
			p := prepareDeadlineHold(t, w)
			view := p.View()
			entry := view.Plan.Entries[0]
			if !entry.HoldEligible || !entry.HoldArmed || entry.HoldRefusal != "" || entry.UnarmedReason() != "" {
				t.Fatalf("%s/%d: native deadline prevented arming: %+v", kind, seconds, entry)
			}
			effective, err := defaults.Template(view.Workflow.Spec.TemplateDefaults, &view.Workflow.Spec.Templates[0])
			compositionOK(t, err)
			authored, err := defaults.Template(w.Spec.TemplateDefaults, &w.Spec.Templates[0])
			compositionOK(t, err)
			if !reflect.DeepEqual([]any{effective.ActiveDeadlineSeconds, effective.Timeout, view.Workflow.Spec.ActiveDeadlineSeconds}, []any{authored.ActiveDeadlineSeconds, authored.Timeout, w.Spec.ActiveDeadlineSeconds}) {
				t.Fatal("arming changed authored deadline")
			}
			if !strings.Contains(strings.Join(holdCommand(view.Workflow.Spec.Templates[0]), " "), "oberth-hold") {
				t.Fatal("armed step was not wrapped")
			}
		}
	}
	control, _, _ := fixture(t, nativebinding.Preparation{Assist: true, HoldTTL: 20 * time.Minute, HelperImage: "oberth.ci/helper:1"})
	if !control.View().Plan.Entries[0].HoldArmed {
		t.Fatal("unbounded Pod no longer arms")
	}
}

func TestRepositoryBuildArmsHoldsWithNativeDeadlines(t *testing.T) {
	document, err := os.ReadFile("../../.oberth/build.yaml")
	compositionOK(t, err)
	view := prepareDeadlineDocument(t, document).View()
	armed := 0
	for _, entry := range view.Plan.Entries {
		if entry.HoldArmed {
			armed++
		}
	}
	t.Logf("unmodified .oberth/build.yaml: %d armed steps", armed)
	if armed == 0 {
		t.Fatal("repository build lost all live fix/resume steps", view.Plan)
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
	return prepareDeadlineDocument(t, document)
}

func prepareDeadlineDocument(t *testing.T, document []byte) *admissioncontract.PreparedAdmission {
	t.Helper()
	sha, blob := strings.Repeat("a", 40), strings.Repeat("b", 40)
	r := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeSubmit, Repository: "forge/org/repo", RunID: "run-0000000000000001", Ref: "refs/heads/topic", ObjectSHA: sha, CommitSHA: sha, Trigger: model.TriggerBranch, SelectedFile: ".oberth/build.yaml", FileBlob: blob, Document: document,
		SourceReceipt:   sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: "forge/org/repo", Commit: sha}, ObjectSHA: sha, File: ".oberth/build.yaml", Blob: blob, DocumentDigest: sourcecontract.Digest(document)},
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: account(t, identityname.PipelineCI, "")}}
	for _, path := range []string{"oberth/policy/names", "oberth/policy/identity"} {
		r.Grants = append(r.Grants, admissioncontract.GrantEvidence{Repository: r.Repository, File: r.SelectedFile, Step: "lint-and-guards-pass", Kind: "secret", Path: path, Revision: "operator-approval", State: admissioncontract.StateVerified})
	}
	e := argojob.New(argojob.Config{SecretStore: secretDelivery(), Accounts: fake.Accounts{Names: map[string]string{r.IdentityRequest.PipelineAccount: "pipeline-uid", account(t, identityname.StepCI, "lint-and-guards-pass"): "lint-uid"}}})
	hooks := e.Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile, Assist: true, HoldTTL: 20 * time.Minute, HelperImage: secretHelperTestImage})
	hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		return sourcecontract.Binding{Descriptor: d, RepositoryID: 1, Revision: r.SourceReceipt.Revision, Export: sourcecontract.Export{Ref: sourcecontract.Ref{Name: r.Ref, ObjectSHA: sha, CommitSHA: sha}, DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: sha, CommitSHA: sha}}}, nil
	}
	policy := argoworkflow.Policy{ServerNamespace: "oberth", ArgoNamespace: "ci", PVCClaims: map[string]bool{"build-cache": true}, SecretstoreAddress: secretDelivery().Address}
	p, err := argoworkflow.Prepare(t.Context(), r, policy, hooks)
	compositionOK(t, err)
	return p
}
