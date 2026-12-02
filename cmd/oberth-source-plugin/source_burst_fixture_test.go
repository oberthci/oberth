package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"github.com/oberthci/oberth/internal/gitcache/contracttest"
	"path/filepath"
	"sync/atomic"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	authv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type sourceBurstFixture struct {
	git     *gittest.Fixture
	state   *store.Store
	cache   *gitcache.Cache
	permits sourcedelivery.Permits
	builds  atomic.Int64
	pods    map[string]*corev1.Pod
}

func newSourceBurstFixture(t *testing.T, budgets sourcedelivery.Budgets) *sourceBurstFixture {
	contracttest.NativeProcess(t)
	t.Helper()
	f := &sourceBurstFixture{git: gittest.New(t), pods: map[string]*corev1.Pod{}}
	payload := make([]byte, 1<<20)
	_, err := rand.Read(payload)
	storeOK(t, err)
	f.git.Write(t, "payload.bin", payload)
	f.git.Commit = f.git.CommitFile(t, "Add burst payload")
	f.git.Git(t, f.git.Work, "push", f.git.Bare, "HEAD:refs/heads/main")
	f.state, err = store.Create(t.Context(), filepath.Join(t.TempDir(), "state.sqlite"), store.DefaultOptions(instant))
	storeOK(t, err)
	t.Cleanup(func() { storeOK(t, f.state.Close()) })
	storeOK(t, f.state.RegisterUpstream(t.Context(), stateport.Action{Actor: "fixture"}, store.Upstream{Name: "origin", Org: "team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}))
	f.cache, err = gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(f.git.Root, "cache"), Scratch: filepath.Join(f.git.Root, "scratch"), Binary: f.git.Binary, SourceDelivery: &budgets, Permits: &f.permits, Observe: func(s sourcedelivery.Summary) { f.builds.Add(int64(s.Leaders)) }})
	storeOK(t, err)
	t.Cleanup(func() { storeOK(t, f.cache.Close()) })
	return f
}

func (f *sourceBurstFixture) seed(t *testing.T, runs, repositories int) {
	t.Helper()
	bindings := make([]sourcecontract.Binding, repositories)
	for i := range repositories {
		name := fmt.Sprintf("origin/team/burst-%d", i)
		repo, err := f.state.RegisterRepository(t.Context(), stateport.Action{Actor: "fixture"}, name)
		storeOK(t, err)
		storeOK(t, f.cache.Init(t.Context(), name))
		path := filepath.Join(f.git.Root, "cache", "origin", "team", fmt.Sprintf("burst-%d.git", i))
		f.git.Git(t, path, "fetch", f.git.Bare, "+refs/heads/*:refs/heads/*")
		b := f.git.Binding()
		b.RepositoryID, b.Revision.Repository = repo.ID, name
		bindings[i] = b
	}
	for i := range runs {
		b := bindings[i%repositories]
		// Each real sealed binding has a different consuming template: no warm joins.
		b.Template = fmt.Sprintf("build-%d", i)
		f.accept(t, i, b)
	}
}

func (f *sourceBurstFixture) accept(t *testing.T, i int, b sourcecontract.Binding) {
	t.Helper()
	id := fmt.Sprintf("burst-%d", i)
	p := admissioncontract.PreparedView{Workflow: &wfv1.Workflow{}, RunID: id, Repository: b.Revision.Repository, Ref: "refs/heads/main", ObjectSHA: f.git.Commit, CommitSHA: f.git.Commit, Trigger: model.TriggerBranch, SourceBindings: []sourcecontract.Binding{b}}
	p.Identity.Namespace = "runs"
	sealed, err := admissioncontract.Seal(p)
	storeOK(t, err)
	r := model.CIRequest{ReceiveID: id, Repo: p.Repository, Ref: p.Ref, ObjectSHA: p.ObjectSHA, CommitSHA: new(p.CommitSHA), Trigger: p.Trigger}
	r.Actor.Identity, r.Actor.AuthMethod = "fixture", "cert"
	accepted, err := f.state.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: id, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: sealed}}})
	storeOK(t, err)
	if !accepted.Fresh || len(accepted.Runs) != 1 {
		t.Fatal("burst admission was not recorded", accepted)
	}
	binding := nativebinding.RunBinding{RunID: id, RepositoryID: b.RepositoryID, Ref: p.Ref, Trigger: string(p.Trigger), Revision: b.Revision, Identity: sealed.View().Digest, SpecSHA256: sealed.View().SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: id, UID: id + "-uid"}}
	storeOK(t, f.state.BindWorkflow(t.Context(), stateport.Action{Actor: "fixture"}, binding))
	storeOK(t, f.cache.Keep(t.Context(), id, accepted.Runs[0].Admission.SourceBindings))
	f.pods[id] = &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "runs", Name: id, UID: types.UID(id + "-pod"), OwnerReferences: []metav1.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: id, UID: types.UID(id + "-uid"), Controller: new(true)}}}, Spec: corev1.PodSpec{ServiceAccountName: "executor"}}
}

// Only the Kubernetes network boundary is substituted. Authentication, stored
// admission lookup, exact Git staging and HTTP receipt delivery remain real.
func (f *sourceBurstFixture) authentication() sourcedelivery.KubernetesAuth {
	return sourcedelivery.KubernetesAuth{
		Review: func(_ context.Context, r *authv1.TokenReview) (*authv1.TokenReview, error) {
			if f.pods[r.Spec.Token] == nil {
				return &authv1.TokenReview{}, nil
			}
			return &authv1.TokenReview{Status: authv1.TokenReviewStatus{Authenticated: true, User: authv1.UserInfo{Username: "system:serviceaccount:runs:executor", Extra: map[string]authv1.ExtraValue{"authentication.kubernetes.io/pod-name": {r.Spec.Token}, "authentication.kubernetes.io/pod-uid": {r.Spec.Token + "-pod"}}}}}, nil
		},
		Pod: func(_ context.Context, ns, name string) (*corev1.Pod, error) {
			if ns != "runs" {
				return nil, fmt.Errorf("unexpected namespace")
			}
			return f.pods[name], nil
		},
	}
}
