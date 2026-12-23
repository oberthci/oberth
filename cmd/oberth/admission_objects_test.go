package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"io"
	scheduling "k8s.io/api/scheduling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	auth "k8s.io/api/authorization/v1"
	core "k8s.io/api/core/v1"
	storage "k8s.io/api/storage/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
)

func admissionObjectOwner(t *testing.T) (*serverOwners, *kubefake.Clientset, *wffake.Clientset) {
	t.Helper()
	f := fixtureServer(t)
	kube := kubefake.NewClientset(&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "pipeline", Namespace: "ci", UID: "pipeline-uid"}})
	kube.PrependReactor("create", "selfsubjectaccessreviews", func(a kt.Action) (bool, runtime.Object, error) {
		review := a.(kt.CreateAction).GetObject().(*auth.SelfSubjectAccessReview).DeepCopy()
		review.Status.Allowed = true
		return true, review, nil
	})
	argo := wffake.NewSimpleClientset()
	c := &composition{identity: &serverIdentity{}, config: f.config, clock: f.deps.clock, health: &health{}, diagnostic: io.Discard}
	c.config.PipelineNamespace = "ci"
	c.config.Namespace = "oberth"
	o := &serverOwners{c: c, cluster: clusterClients{Kube: kube, Argo: argo}}
	part, err := o.nativePart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := part.Close(t.Context()); err != nil {
			t.Error(err)
		}
	})
	return o, kube, argo
}

func objectAdmissionRequest(t *testing.T, class string) admissioncontract.PrepareRequest {
	t.Helper()
	w := wf.Workflow{TypeMeta: meta.TypeMeta{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow"}, Spec: wf.WorkflowSpec{Entrypoint: "main", PodPriorityClassName: class, Templates: []wf.Template{{Name: "main", Container: &core.Container{Image: "example.test/build:1", Command: []string{"true"}}}}}}
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	return admissioncontract.PrepareRequest{Mode: admissioncontract.ModeInspect, Repository: "forge/org/repo", SelectedFile: ".oberth/build.yaml", Trigger: model.TriggerBranch, Document: raw, IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: "pipeline"}}
}

func TestAdmissionMissingPriorityBeforeCreate(t *testing.T) {
	o, kube, argo := admissionObjectOwner(t)
	r := objectAdmissionRequest(t, "closeaudit-missing-priority")
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{ServerNamespace: "oberth"}, objectAdmissionHooks(o))
	if p != nil || err == nil || !strings.Contains(err.Error(), "PriorityClass closeaudit-missing-priority missing") {
		t.Fatalf("missing class was not named at admission: prepared=%v error=%v", p != nil, err)
	}
	for _, a := range append(kube.Actions(), argo.Actions()...) {
		if a.GetVerb() == "create" && (a.GetResource().Resource == "pods" || a.GetResource().Resource == "workflows") {
			t.Fatal("admission created work", a)
		}
	}
}

func TestAdmissionUnknownOberthFeatureBeforeCreate(t *testing.T) {
	o, kube, argo := admissionObjectOwner(t)
	r := objectAdmissionRequest(t, "")
	r.Document = []byte(strings.Replace(string(r.Document), `"entrypoint":"main"`, `"entrypoint":"main","oberthFutureFeature":true`, 1))
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, objectAdmissionHooks(o))
	if p != nil || err == nil || !strings.Contains(err.Error(), "needs a newer server") || !strings.Contains(err.Error(), "spec.oberthFutureFeature") {
		t.Fatalf("missing feature diagnosis: %v", err)
	}
	if len(kube.Actions()) != 0 || len(argo.Actions()) != 0 {
		t.Fatal("unknown feature reached cluster", kube.Actions(), argo.Actions())
	}
}

func objectAdmissionHooks(o *serverOwners) admissioncontract.PrepareHooks {
	hooks := o.native.Hooks(nativebinding.Preparation{Repository: "forge/org/repo", File: ".oberth/build.yaml"})
	hooks.TypicalCPU = nil
	return hooks
}

func TestAdmissionClassVisibilityBeforeRead(t *testing.T) {
	o, kube, _ := admissionObjectOwner(t)
	kube.PrependReactor("create", "selfsubjectaccessreviews", func(a kt.Action) (bool, runtime.Object, error) {
		review := a.(kt.CreateAction).GetObject().(*auth.SelfSubjectAccessReview).DeepCopy()
		attr := review.Spec.ResourceAttributes
		if attr.Verb != "get" || attr.Name != "private" || attr.Namespace != "" {
			t.Fatal("wrong visibility scope", attr)
		}
		review.Status.Allowed = false
		return true, review, nil
	})
	o.cluster.collectionKube = kubefake.NewClientset(&scheduling.PriorityClass{ObjectMeta: meta.ObjectMeta{Name: "private"}})
	_, err := argoworkflow.Prepare(t.Context(), objectAdmissionRequest(t, "private"), argoworkflow.Policy{}, objectAdmissionHooks(o))
	var authored *argoworkflow.AdmissionError
	if !errors.As(err, &authored) || len(authored.Findings) != 1 || authored.Findings[0].Code != "object_visibility" {
		t.Fatal(err)
	}
	for _, a := range kube.Actions() {
		if a.GetResource().Resource != "selfsubjectaccessreviews" {
			t.Fatal("invisible object was probed", a)
		}
	}
	if len(kube.Actions()) != 1 || len(o.cluster.collectionKube.(*kubefake.Clientset).Actions()) != 0 {
		t.Fatal("visibility retried or used another credential")
	}
}

func TestAdmissionDeniedClassReadAcknowledgesMissingObject(t *testing.T) {
	for _, exists := range []bool{false, true} {
		t.Run(fmt.Sprint(exists), func(t *testing.T) {
			checkAdmissionDeniedClassRead(t, exists)
		})
	}
}

func checkAdmissionDeniedClassRead(t *testing.T, exists bool) {
	t.Helper()
	o, kube, argo := admissionObjectOwner(t)
	const name = "walk-v0-30-46-missing-class"
	if exists {
		if err := kube.Tracker().Add(&scheduling.PriorityClass{ObjectMeta: meta.ObjectMeta{Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	kube.PrependReactor("get", "priorityclasses", func(a kt.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(scheduling.Resource("priorityclasses"), name, errors.New("outside resourceNames"))
	})
	p, err := argoworkflow.Prepare(t.Context(), objectAdmissionRequest(t, name), argoworkflow.Policy{}, objectAdmissionHooks(o))
	var authored *argoworkflow.AdmissionError
	if p != nil || !errors.As(err, &authored) || len(authored.Findings) != 1 {
		t.Fatal("denied class must remain refused", p, err)
	}
	want := admissioncontract.Finding{Code: "object_visibility", Path: "spec.podPriorityClassName", Reason: "cluster object missing or not readable", Remedy: "Create the named object or correct its name, or ask the operator for read access."}
	if f := authored.Findings[0]; f != want {
		t.Fatalf("denied read overstates existence: %+v", f)
	}
	if !strings.Contains(err.Error(), "PriorityClass "+name) {
		t.Fatal("object context lost", err)
	}
	if len(kube.Actions()) != 2 || len(argo.Actions()) != 0 {
		t.Fatal("denied read retried or created work", kube.Actions(), argo.Actions())
	}
}

func TestAdmissionClassReadFailuresKeepOperationalDiagnosis(t *testing.T) {
	for _, stage := range []string{"review", "read", "evaluation"} {
		t.Run(stage, func(t *testing.T) {
			assertOperationalClassRead(t, stage)
		})
	}
}

func TestAdmissionInstalledClassAndAliasKeepNativeAcceptance(t *testing.T) {
	for _, class := range []string{"installed", "oberth-run-qualification"} {
		t.Run(class, func(t *testing.T) {
			o, kube, argo := admissionObjectOwner(t)
			name := class
			if class == "oberth-run-qualification" {
				name = "oberth-run-oberth-qualification"
			}
			if err := kube.Tracker().Add(&scheduling.PriorityClass{ObjectMeta: meta.ObjectMeta{Name: name}}); err != nil {
				t.Fatal(err)
			}
			p, err := argoworkflow.Prepare(t.Context(), objectAdmissionRequest(t, class), argoworkflow.Policy{ServerNamespace: "oberth"}, objectAdmissionHooks(o))
			if err != nil || p == nil {
				t.Fatal(err)
			}
			if p.View().Workflow.Spec.PodPriorityClassName != name {
				t.Fatal("native class changed")
			}
			assertClassAdmissionActions(t, kube.Actions(), name)
			if len(argo.Actions()) != 0 {
				t.Fatal("class admission created work")
			}
		})
	}
}

func submitObjectRequest(r admissioncontract.PrepareRequest) admissioncontract.PrepareRequest {
	r.Mode = admissioncontract.ModeSubmit
	r.IdentityRequest.Mode = r.Mode
	r.RunID = "run-1"
	r.Ref = "refs/heads/topic"
	r.ObjectSHA = strings.Repeat("a", 40)
	r.CommitSHA = r.ObjectSHA
	r.FileBlob = strings.Repeat("b", 40)
	r.SourceReceipt = sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: r.Repository, Commit: r.CommitSHA}, ObjectSHA: r.ObjectSHA, File: r.SelectedFile, Blob: r.FileBlob, DocumentDigest: sourcecontract.Digest(r.Document)}
	return r
}

func TestAdmissionMissingAccountNamesEffectiveObjectBeforeCreate(t *testing.T) {
	o, kube, argo := admissionObjectOwner(t)
	if err := kube.Tracker().Delete(core.SchemeGroupVersion.WithResource("serviceaccounts"), "ci", "pipeline"); err != nil {
		t.Fatal(err)
	}
	r := submitObjectRequest(objectAdmissionRequest(t, ""))
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, objectAdmissionHooks(o))
	if p != nil || err == nil || !strings.Contains(err.Error(), "ServiceAccount pipeline missing") || !apierrors.IsNotFound(err) {
		t.Fatal("missing effective account unnamed", err)
	}
	if len(kube.Actions()) != 1 || kube.Actions()[0].GetVerb() != "get" || len(argo.Actions()) != 0 {
		t.Fatal("missing account triggered work", kube.Actions(), argo.Actions())
	}
}

func TestAdmissionParameterizedClassDoesNotProbeExpression(t *testing.T) {
	o, kube, argo := admissionObjectOwner(t)
	r := objectAdmissionRequest(t, "{{workflow.parameters.class}}")
	var w wf.Workflow
	if err := json.Unmarshal(r.Document, &w); err != nil {
		t.Fatal(err)
	}
	w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "class", Value: wf.AnyStringPtr("installed")}}
	var marshalErr error
	r.Document, marshalErr = json.Marshal(w)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, objectAdmissionHooks(o))
	if err != nil || p == nil {
		t.Fatal(err)
	}
	for _, a := range kube.Actions() {
		if a.GetResource().Resource != "serviceaccounts" {
			t.Fatal("parameter expression was probed", a)
		}
	}
	if len(argo.Actions()) != 0 {
		t.Fatal("native work created")
	}
}

func TestAdmissionMissingStorageClassNamesObject(t *testing.T) {
	o, kube, argo := admissionObjectOwner(t)
	r := objectAdmissionRequest(t, "")
	r.Document = []byte(strings.Replace(string(r.Document), `"entrypoint":"main"`, `"entrypoint":"main","volumeClaimTemplates":[{"metadata":{"name":"cache"},"spec":{"storageClassName":"absent-storage"}}]`, 1))
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, objectAdmissionHooks(o))
	if p != nil || err == nil || !strings.Contains(err.Error(), "StorageClass absent-storage missing") {
		t.Fatal(err)
	}
	for _, a := range kube.Actions() {
		if a.GetResource().Resource != "selfsubjectaccessreviews" && a.GetResource().Resource != "storageclasses" {
			t.Fatal("unexpected admission probe", a)
		}
	}
	if len(kube.Actions()) != 2 || len(argo.Actions()) != 0 {
		t.Fatal("storage class validation scheduled or retried")
	}
}

func TestAdmissionObjectContextCancellationDoesNotRead(t *testing.T) {
	o, kube, _ := admissionObjectOwner(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := argoworkflow.Prepare(ctx, objectAdmissionRequest(t, "missing"), argoworkflow.Policy{}, objectAdmissionHooks(o))
	if !errors.Is(err, context.Canceled) || len(kube.Actions()) != 0 {
		t.Fatal(err, kube.Actions())
	}
}

func assertOperationalClassRead(t *testing.T, stage string) {
	t.Helper()
	o, kube, _ := admissionObjectOwner(t)
	cause := apierrors.NewServiceUnavailable("cluster read unavailable")
	resource := "priorityclasses"
	verb := "get"
	if stage != "read" {
		resource = "selfsubjectaccessreviews"
		verb = "create"
	}
	kube.PrependReactor(verb, resource, func(a kt.Action) (bool, runtime.Object, error) {
		if stage == "evaluation" {
			return true, &auth.SelfSubjectAccessReview{Status: auth.SubjectAccessReviewStatus{EvaluationError: "authorization backend unavailable"}}, nil
		}
		return true, nil, cause
	})
	_, err := argoworkflow.Prepare(t.Context(), objectAdmissionRequest(t, "installed"), argoworkflow.Policy{}, objectAdmissionHooks(o))
	var authored *argoworkflow.AdmissionError
	if errors.As(err, &authored) || publicerr.Classify(err).Code() != publicerr.Unavailable {
		t.Fatal("operational failure became authored refusal", err)
	}
	if stage != "evaluation" && !errors.Is(err, cause) {
		t.Fatal("lost operational cause", err)
	}
	want := 1
	if stage == "read" {
		want = 2
	}
	if len(kube.Actions()) != want {
		t.Fatal("retried or probed after authorization failure", kube.Actions())
	}
}

func assertClassAdmissionActions(t *testing.T, actions []kt.Action, name string) {
	t.Helper()
	reviews, reads := 0, 0
	for _, a := range actions {
		switch a.GetResource().Resource {
		case "selfsubjectaccessreviews":
			reviews++
		case "priorityclasses":
			reads++
			if a.GetVerb() != "get" || a.(kt.GetAction).GetName() != name {
				t.Fatal(a)
			}
		case "serviceaccounts":
			if a.GetNamespace() != "ci" || a.GetVerb() != "get" {
				t.Fatal("account read escaped pipeline", a)
			}
		default:
			t.Fatal("unexpected admission action", a)
		}
	}
	if reviews != 1 || reads != 1 {
		t.Fatal("class admission did extra work", actions)
	}
}

func TestAdmissionExistingStorageClassForClaimTemplate(t *testing.T) {
	o, kube, argo := admissionObjectOwner(t)
	_, err := kube.StorageV1().StorageClasses().Create(t.Context(), &storage.StorageClass{ObjectMeta: meta.ObjectMeta{Name: "installed-storage"}, Provisioner: "example.test/storage"}, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	kube.ClearActions()
	r := objectAdmissionRequest(t, "")
	r.Document = []byte(strings.Replace(string(r.Document), `"entrypoint":"main"`, `"entrypoint":"main","volumeClaimTemplates":[{"metadata":{"name":"cache"},"spec":{"storageClassName":"installed-storage"}}]`, 1))
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, objectAdmissionHooks(o))
	if err != nil || p == nil {
		t.Fatal("existing storage class refused", err)
	}
	reads := 0
	for _, a := range kube.Actions() {
		if a.GetResource().Resource == "storageclasses" {
			get, ok := a.(kt.GetAction)
			if !ok || get.GetName() != "installed-storage" || a.GetNamespace() != "" {
				t.Fatal("class read escaped cluster scope", a)
			}
			reads++
		}
	}
	if reads != 1 || len(argo.Actions()) != 0 {
		t.Fatal("admission retried or created work", reads, argo.Actions())
	}
}
