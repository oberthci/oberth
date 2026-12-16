package main

import (
	"context"
	"errors"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

type patchWorkflows struct{ argofake.Workflows }

func (p *patchWorkflows) Create(ctx context.Context, w *wf.Workflow, o meta.CreateOptions) (*wf.Workflow, error) {
	out, err := p.Workflows.Create(ctx, w, o)
	if err == nil {
		p.Object.UID = types.UID("patch-" + w.Name)
		out.UID = p.Object.UID
	}
	return out, err
}

type patchBindingStore struct {
	*store.Store
	refuse bool
	writes int
}

func (s *patchBindingStore) BindWorkflow(ctx context.Context, a stateport.Action, b nativebinding.RunBinding) error {
	s.writes++
	if s.refuse {
		return errors.New("binding unavailable")
	}
	return s.Store.BindWorkflow(ctx, a, b)
}

const patchAdapterID = "1234567890abcdef1234567890abcdef"

func TestAssistPatchAdapterDoesNotRecoverBinding(t *testing.T) {
	t.Parallel()
	for _, bound := range []bool{false, true} {
		t.Run(map[bool]string{false: "unbound", true: "bound"}[bound], func(t *testing.T) { checkPatchReadBinding(t, bound) })
	}
}

func patchAdapterNative(t *testing.T, bound bool) (*patchBindingStore, *patchWorkflows, *argojob.Executor) {
	t.Helper()
	f := newDeliveryFixture(t)
	v := f.run.Admission.Clone()
	v.RunID = patchAdapterID
	p, err := admissioncontract.Seal(v)
	if err != nil {
		t.Fatal(err)
	}
	a := actor.Actor{Identity: "operator", AuthMethod: "cert"}
	ci := model.CIRequest{ReceiveID: v.RunID, Repo: v.Repository, Ref: v.Ref,
		ObjectSHA: v.ObjectSHA, CommitSHA: &v.CommitSHA, Trigger: v.Trigger, Actor: a}
	_, err = f.o.c.store.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: ci.ReceiveID,
		Repository: ci.Repo, Actor: a, Runs: []stateport.Acceptance{{Request: ci, Prepared: p}}})
	if err != nil {
		t.Fatal(err)
	}
	runs := &patchBindingStore{Store: f.o.c.store, refuse: !bound}
	workflows := &patchWorkflows{}
	binding, createErr := newTestExecutor(t, argojob.Config{Runs: runs, Workflows: workflows}).Create(t.Context(), p)
	err = createErr
	if (err == nil) != bound || workflows.Object == nil {
		r, _ := runs.Run(t.Context(), v.RunID)
		t.Fatal("native create fixture", err, errors.Unwrap(err), binding, r.Origin, runs.writes)
	}
	runs.refuse, runs.writes = false, 0
	native := newTestExecutor(t, argojob.Config{Runs: runs, Workflows: workflows})
	return runs, workflows, native
}

func checkPatchReadBinding(t *testing.T, bound bool) {
	t.Helper()
	runs, workflows, native := patchAdapterNative(t, bound)

	before, err := runs.Run(t.Context(), patchAdapterID)
	if err != nil {
		t.Fatal(err)
	}
	_, audit, err := runs.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	page, err := (heldRuns{native}).Patch(t.Context(), before, apicontract.RunPatchArgs{ID: patchAdapterID})
	if err == nil || page.Patch != "" {
		t.Fatal("ordinary read not refused", page, err)
	}
	after, err := runs.Run(t.Context(), patchAdapterID)
	if err != nil {
		t.Fatal(err)
	}
	_, finalAudit, err := runs.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	tracked := reflect.ValueOf(native).Elem().FieldByName("tracked").Len()
	if !reflect.DeepEqual(before, after) || audit != finalAudit || runs.writes != 0 || tracked != 0 || workflows.Gets != 0 {
		t.Fatalf("patch read changed binding/history/tracking: revisions %d/%d, audit %+v/%+v, writes %d, tracking %d, native reads %d", before.Revision, after.Revision, audit, finalAudit, runs.writes, tracked, workflows.Gets)
	}
}
