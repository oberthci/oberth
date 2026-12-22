package argojob_test

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strconv"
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
		for _, seconds := range []int{1, 600, 900, 2400, 86400} {
			checkHoldArmingPreservesDeadline(t, kind, seconds)
		}
	}
	control, _, _ := fixture(t, nativebinding.Preparation{Assist: true, HoldTTL: 20 * time.Minute, HelperImage: "oberth.ci/helper:1"})
	if !control.View().Plan.Entries[0].HoldArmed {
		t.Fatal("unbounded Pod no longer arms")
	}
}

func checkHoldArmingPreservesDeadline(t *testing.T, kind string, seconds int) {
	t.Helper()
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
	if authored.ActiveDeadlineSeconds != nil {
		found := holdCommandDeadline(*effective)
		if found != authored.ActiveDeadlineSeconds.String() || effective.ActiveDeadlineSeconds.String() != strconv.Itoa(seconds+1500) {
			t.Fatal("command or native deadline changed", found)
		}
	}
	if !reflect.DeepEqual([]any{effective.Timeout, view.Workflow.Spec.ActiveDeadlineSeconds}, []any{authored.Timeout, w.Spec.ActiveDeadlineSeconds}) {
		t.Fatal("arming changed authored deadline")
	}
	if !strings.Contains(strings.Join(holdCommand(view.Workflow.Spec.Templates[0]), " "), "oberth-hold") {
		t.Fatal("armed step was not wrapped")
	}
}

func TestRepositoryBuildArmsHoldsWithNativeDeadlines(t *testing.T) {
	document, err := os.ReadFile("../../.oberth/build.yaml")
	compositionOK(t, err)
	w, err := argoworkflow.Decode(document)
	compositionOK(t, err)
	// Remove credential intent and make named caches read-only in this control
	// so only deadline and repeated-template behavior determine arming.
	for i := range w.Spec.Volumes {
		if pvc := w.Spec.Volumes[i].PersistentVolumeClaim; pvc != nil {
			pvc.ReadOnly = true
		}
	}
	for i := range w.Spec.Templates {
		leaf := &w.Spec.Templates[i]
		if leaf.Container != nil {
			for j := range leaf.Container.VolumeMounts {
				if leaf.Container.VolumeMounts[j].Name == "seed" {
					leaf.Container.VolumeMounts[j].ReadOnly = true
				}
			}
		}
		if leaf.Name == "policy-names-pass" {
			delete(leaf.Metadata.Annotations, argoworkflow.SecretPathsAnnotation)
			leaf.Container.Command = []string{"bash", "hack/static.sh"}
			leaf.Container.Args = nil
		}
	}
	view := prepareDeadlineHold(t, w).View()
	checkArmingFloor(t, view.Plan, 42, 42)
	checkArmedWrappers(t, view)
}

func TestRepositoryBuildSharedVolumeArmingFloor(t *testing.T) {
	document, err := os.ReadFile("../../.oberth/build.yaml")
	compositionOK(t, err)
	view := prepareDeadlineDocument(t, document).View()
	checkArmingFloor(t, view.Plan, 42, 42)
	// Each source-bearing named template binds once, regardless of reuse.
	// The store-shard template added for #2499 brings the total to 12.
	if len(view.SourceBindings) != 12 {
		t.Fatal("named template reuse changed source binding count", len(view.SourceBindings))
	}
	for _, entry := range view.Plan.Entries {
		if entry.Name == "cache-warm" || entry.Name == "cache-save" {
			checkSeedWriterPatchOnly(t, entry)
			continue
		}
		if entry.Name != "policy-names-pass" {
			checkPublicBuildArmed(t, entry)
			continue
		}
		if !entry.SecretRoute || !entry.HoldArmed || !entry.HoldEligible || entry.HoldPatchOnly != "reads a secret" {
			t.Fatal("repository secret step lost patch-only mode", entry)
		}
	}
	checkArmedWrappers(t, view)
}

func checkPublicBuildArmed(t *testing.T, entry admissioncontract.PlanEntry) {
	t.Helper()
	if !entry.HoldArmed || !entry.HoldEligible || entry.SecretRoute || entry.HoldRefusal != "" {
		t.Fatal("repository build per-run cache prevented arming", entry)
	}
}

func checkSeedWriterPatchOnly(t *testing.T, entry admissioncontract.PlanEntry) {
	t.Helper()
	if !entry.HoldArmed || !entry.HoldEligible || entry.HoldPatchOnly != "shared storage" {
		t.Fatal("shared seed writer lost patch-only mode", entry)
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

func prepareDeadlineDocument(t *testing.T, document []byte, templates ...*wf.WorkflowTemplate) *admissioncontract.PreparedAdmission {
	t.Helper()
	policy := argoworkflow.Policy{ServerNamespace: "oberth", ArgoNamespace: "ci", PVCClaims: map[string]bool{"build-cache": true, "build-lint-cache": true}, SecretstoreAddress: secretDelivery().Address}
	return prepareArmingDocument(t, document, policy, templates...)
}

func prepareArmingDocument(t *testing.T, document []byte, policy argoworkflow.Policy, templates ...*wf.WorkflowTemplate) *admissioncontract.PreparedAdmission {
	t.Helper()
	return prepareArmingRequest(t, armingRequest(t, document), policy, templates...)
}

func armingRequest(t *testing.T, document []byte) admissioncontract.PrepareRequest {
	t.Helper()
	sha, blob := strings.Repeat("a", 40), strings.Repeat("b", 40)
	return admissioncontract.PrepareRequest{Mode: admissioncontract.ModeSubmit, Repository: "forge/org/repo", RunID: "run-0000000000000001", Ref: "refs/heads/topic", ObjectSHA: sha, CommitSHA: sha, Trigger: model.TriggerBranch, SelectedFile: ".oberth/build.yaml", FileBlob: blob, Document: document,
		SourceReceipt:   sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: "forge/org/repo", Commit: sha}, ObjectSHA: sha, File: ".oberth/build.yaml", Blob: blob, DocumentDigest: sourcecontract.Digest(document)},
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: account(t, identityname.PipelineCI, "")}}
}

func prepareArmingRequest(t *testing.T, r admissioncontract.PrepareRequest, policy argoworkflow.Policy, templates ...*wf.WorkflowTemplate) *admissioncontract.PreparedAdmission {
	t.Helper()
	policy.SecretPresent = func(context.Context, admissioncontract.GrantEvidence) (bool, error) { return true, nil }
	for _, path := range []string{"oberth/policy/names", "oberth/policy/identity"} {
		r.Grants = append(r.Grants, admissioncontract.GrantEvidence{Repository: r.Repository, File: r.SelectedFile, Step: "policy-names-pass", Kind: "secret", Path: path, Revision: "operator-approval", State: admissioncontract.StateVerified})
	}
	accounts := map[string]string{r.IdentityRequest.PipelineAccount: "pipeline-uid", account(t, identityname.StepCI, "policy-names-pass"): "lint-uid"}
	if policy.Capability != nil {
		r.IdentityRequest.ResourceAccount = policy.Capability.ServiceAccount
		accounts[policy.Capability.ServiceAccount] = "resource-uid"
	}
	e := newTestExecutor(t, argojob.Config{CheckReference: installedFixtureClass, SecretStore: secretDelivery(), Accounts: fake.Accounts{Names: accounts}})
	hooks := e.Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile, Assist: true, HoldTTL: 20 * time.Minute, HelperImage: secretHelperTestImage})
	hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		return sourcecontract.Binding{Descriptor: d, RepositoryID: 1, Revision: r.SourceReceipt.Revision, Export: sourcecontract.Export{Ref: sourcecontract.Ref{Name: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA}, DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA}}}, nil
	}
	if len(templates) > 0 {
		policy.TemplateGetter = func(_ context.Context, name string) (*wf.WorkflowTemplate, error) {
			for _, template := range templates {
				if template.Name == name {
					return template.DeepCopy(), nil
				}
			}
			return nil, nil
		}
	}
	p, err := argoworkflow.Prepare(t.Context(), r, policy, hooks)
	compositionOK(t, err)
	return p
}

func holdCommandDeadline(t wf.Template) string {
	main := t.Container
	if main == nil {
		main = &t.Script.Container
	}
	for _, v := range main.Env {
		if v.Name == "OBERTH_HOLD_DEADLINE_SECONDS" {
			return v.Value
		}
	}
	return ""
}
