package argojob_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
)

func TestHoldShippedWorkflowsArm(t *testing.T) {
	t.Parallel()
	for _, file := range []string{".oberth/build.yaml", ".oberth/release.yaml", ".oberth/walk-vm.yaml", "docs/examples/build.yaml", "docs/examples/cache.yaml", "docs/examples/release.yaml", "docs/examples/pin.yaml"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			checkShippedHold(t, file)
		})
	}
}

func checkShippedHold(t *testing.T, file string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../..", file))
	compositionOK(t, err)
	prepared := prepareShippedHold(t, file, raw).View()
	selected, armed := armedShippedSource(t, prepared)
	original, err := argoworkflow.Decode(raw)
	compositionOK(t, err)
	if !reflect.DeepEqual(original.GetTemplateByName(selected).Inputs.Artifacts, prepared.Workflow.GetTemplateByName(selected).Inputs.Artifacts) {
		t.Fatal("source binding declaration changed")
	}
	// Admission uses the entire authored graph. Instantiate an armed source
	// leaf to inspect its complete native Pod without running earlier work.
	w := prepared.Workflow.DeepCopy()
	w.Spec.Entrypoint = selected
	w.Spec.OnExit = ""
	pod := renderShippedHoldPod(t, w)
	captureHoldPluginPod(t, strings.ReplaceAll(file, "/", "-")+"-issued", pod)
	assertShippedTimingPod(t, pod)
	t.Logf("full authored graph: %d armed entries; native Pod from %s", armed, selected)
}

func armedShippedSource(t *testing.T, prepared admissioncontract.PreparedView) (string, int) {
	t.Helper()
	selected := ""
	armed := 0
	for _, entry := range prepared.Plan.Entries {
		if entry.HoldEligible && !entry.HoldArmed {
			t.Fatal("eligible shipped step did not arm", entry.Name)
		}
		if !entry.HoldArmed {
			continue
		}
		armed++
		leaf := prepared.Workflow.GetTemplateByName(entry.Template)
		if selected == "" && leaf != nil && len(leaf.Inputs.Artifacts) > 0 && len(leaf.Inputs.Parameters) == 0 {
			selected = leaf.Name
		}
	}
	if armed == 0 || selected == "" {
		t.Fatal("shipped workflow has no armed source step", prepared.Plan)
	}
	return selected, armed
}

func renderShippedHoldPod(t *testing.T, w *wf.Workflow) *core.Pod {
	t.Helper()
	directory := t.TempDir()
	data, err := json.Marshal(w)
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(filepath.Join(directory, "default.json"), data, 0600))
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthPodEvidencePods$/^default$")
	command.Env = append(os.Environ(), "OBERTH_POD_EVIDENCE_CASES="+directory)
	if output, err := controllertest.Output(command); err != nil {
		t.Fatalf("shipped native Pod: %v\n%s", err, output)
	}
	var pods core.PodList
	readNativeJSON(t, filepath.Join(directory, "default.pods.json"), &pods)
	if len(pods.Items) != 1 {
		t.Fatal("missing shipped native Pod")
	}
	return &pods.Items[0]
}

func assertShippedTimingPod(t *testing.T, pod *core.Pod) {
	t.Helper()
	producers := 0
	for _, c := range append(pod.Spec.Containers, pod.Spec.InitContainers...) {
		assertTimingMounts(t, c)
		if c.Name == "oberth-pod-evidence" || c.Name == "init-artifact-oberth" {
			assertTimingProducer(t, c)
			producers++
		}
		if c.Name == "main" {
			assertTimingInput(t, c, "/oberth-hold-timing")
		}
		if c.Name == "wait" {
			assertTimingInput(t, c, "/mainctrfs/oberth-hold-timing")
		}
	}
	if producers != 1 {
		t.Fatal("source timing producer missing", producers)
	}
}

func prepareShippedHold(t *testing.T, file string, raw []byte) *admissioncontract.PreparedAdmission {
	t.Helper()
	r := armingRequest(t, raw)
	if file == ".oberth/release.yaml" {
		r.Repository = "github/oberthci/oberth"
		r.SourceReceipt.Revision.Repository = r.Repository
	}
	policy := argoworkflow.Policy{ServerNamespace: "oberth", ArgoNamespace: "ci", SecretstoreAddress: secretDelivery().Address, PVCClaims: map[string]bool{"build-cache": true, "build-lint-cache": true, "walk-cache": true, "release-cache": true}}
	policy.SecretPresent = func(context.Context, admissioncontract.GrantEvidence) (bool, error) { return true, nil }
	release := strings.HasSuffix(file, "release.yaml")
	if release {
		r.SelectedFile = ".oberth/release.yaml"
		r.SourceReceipt.File = r.SelectedFile
		r.Ref = "refs/tags/v0.1.0"
		r.Trigger = "tag"
		policy.Release = true
		name, err := identityname.Name(identityname.Key{Repository: r.Repository}, identityname.Pipeline)
		compositionOK(t, err)
		r.IdentityRequest.PipelineAccount = name
	}
	if file == ".oberth/walk-vm.yaml" {
		policy.Capability = &argoworkflow.Capability{Namespace: "oberth-walk", ServiceAccount: "resources", ResourceKinds: []argoworkflow.ResourceKind{{APIVersion: "v1", Kind: "PersistentVolumeClaim", Actions: []string{"create", "delete"}}, {APIVersion: "batch/v1", Kind: "Job", Actions: []string{"create", "delete"}}, {APIVersion: "kubevirt.io/v1", Kind: "VirtualMachineInstance", Actions: []string{"create", "delete"}}}}
		r.IdentityRequest.ResourceAccount = "resources"
	}
	original, err := argoworkflow.Decode(raw)
	compositionOK(t, err)
	accounts := map[string]string{r.IdentityRequest.PipelineAccount: "pipeline-uid", "resources": "resource-uid"}
	for _, leaf := range append(original.Spec.Templates, wf.Template{Name: "*"}) {
		kind := identityname.StepCI
		if release {
			kind = identityname.Step
		}
		name, err := identityname.Name(identityname.Key{Repository: r.Repository, File: r.SelectedFile, Step: leaf.Name}, kind)
		compositionOK(t, err)
		accounts[name] = "step-uid"
	}
	for _, grant := range []struct{ step, kind, path, audience string }{
		{"policy-names-pass", "secret", "oberth/policy/names", ""}, {"policy-names-pass", "secret", "oberth/policy/identity", ""},
		{"*", "configmap", "release-config", ""}, {"*", "secret", "oberth/data/release/signing", ""}, {"*", "secret", "oberth/data/release/github-token", ""},
		{"release-images-pushed", "secret", "oberth/data/release/registry-key", ""}, {"release-secret-reaches-step", "secret", "release/signing-key", ""},
	} {
		r.Grants = append(r.Grants, admissioncontract.GrantEvidence{Repository: r.Repository, File: r.SelectedFile, Step: grant.step, Kind: grant.kind, Path: grant.path, Audience: grant.audience, Revision: "operator-approval", State: admissioncontract.StateVerified})
	}
	e := newTestExecutor(t, argojob.Config{CheckReference: func(ctx context.Context, ref admissioncontract.ClusterReference) error {
		if ref.Kind == "PriorityClass" && ref.Name == "oberth-run-oberth-release" {
			return ctx.Err()
		}
		return installedFixtureClass(ctx, ref)
	}, SecretStore: secretDelivery(), Accounts: fake.Accounts{Names: accounts}, Pods: &fake.Pods{}})
	hooks := e.Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile, Release: release, Assist: true, HelperImage: secretHelperTestImage})
	hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		b := sourcecontract.Binding{Descriptor: d, RepositoryID: 1, Revision: r.SourceReceipt.Revision}
		if d.Kind == sourcecontract.Pinned {
			b.RepositoryID = 2
			b.Revision = sourcecontract.Revision{Repository: d.Repository, Commit: d.Commit}
			b.AuthorizationDigest = sourcecontract.Digest([]byte("approved source"))
		}
		return b, nil
	}
	hooks.ReleaseFacts = func(context.Context) (admissioncontract.ReleaseFacts, error) {
		return admissioncontract.ReleaseFacts{Version: "v0.1.0", TestedCommit: r.CommitSHA, DefaultCommit: r.CommitSHA, BuildStatus: "passed"}, nil
	}
	p, err := argoworkflow.Prepare(t.Context(), r, policy, hooks)
	if err != nil {
		t.Fatalf("shipped %s: %v", file, err)
	}
	return p
}

func TestHoldEmptyIssuedSourceRefuses(t *testing.T) {
	for _, offline := range []bool{false, true} {
		for _, value := range []string{"", " ", "{{workflow.name}}"} {
			t.Run(strconv.FormatBool(offline)+"/"+value, func(t *testing.T) {
				w := timingIsolationWorkflow("source")
				raw, err := json.Marshal(w)
				compositionOK(t, err)
				r := armingRequest(t, raw)
				r.Mode = admissioncontract.ModeInspect
				r.RunID = value
				e := newTestExecutor(t, argojob.Config{SecretStore: secretDelivery(), Accounts: fake.Accounts{Names: map[string]string{r.IdentityRequest.PipelineAccount: "pipeline-uid"}}})
				hooks := e.Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile, Assist: true, HelperImage: secretHelperTestImage})
				hooks.OfflineValidation = offline
				hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
					return sourcecontract.Binding{Descriptor: d, RepositoryID: 1, Revision: r.SourceReceipt.Revision}, nil
				}
				_, err = argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, hooks)
				assertLocationRefusal(t, err, "build", "inputs.source", "plugin.key")
			})
		}
	}
}
