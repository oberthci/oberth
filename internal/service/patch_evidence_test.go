package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// C6 supplies the reviewed patch commit and receive options. C2 decides acceptance
// and evidence; the sealed fixture stands for C4 and is not a deployed native walk.
func TestPatchCommitStartsUnassistedEvidence(t *testing.T) {
	f := setup(t)
	base, fixed := strings.Repeat("c", 40), head
	r := assistedPatchSource(t, f, base)
	refusePatchPromotion(t, f, base, publicerr.Forbidden)
	fresh := acceptPatchPush(t, f, fixed)
	assertFreshPatchOrigin(t, fresh, r.ID)
	assertFreshPatchSource(t, fresh, fixed)
	assertNoAssistPatch(t, fresh.Assistance)
	refusePatchPromotion(t, f, fixed, publicerr.Forbidden)
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: fresh.ID, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: fixed})
	if err != nil {
		t.Fatal(err)
	}
	out, err := call(t.Context())
	if err != nil || out.TestedRunID != fresh.ID || out.CommitSHA != fixed {
		t.Fatal("promotion did not require fresh exact-F green", out, err)
	}
	original, err := f.store.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if original.CommitSHA == nil || *original.CommitSHA != base || !original.Origin.HasAssistance() || original.Assistance.Count != 1 {
		t.Fatal("patch commit changed the assisted run", original)
	}
}

func assistedPatchSource(t *testing.T, f *fixture, base string) stateport.Run {
	t.Helper()
	r := f.seed(stepmodel.RunRunning)
	r.ObjectSHA, r.CommitSHA = base, new(base)
	r.Origin.AssistRequested = true
	r.Origin.WorkflowUID, r.Origin.WorkflowName = "native-assist", "workflow"
	f.store.native.SeedRun(r)
	err := f.store.Assist(t.Context(), stateport.Action{Actor: caller().Identity}, stateport.HoldAction{
		RunID: r.ID, Step: "build", NodeID: "node", PodUID: "pod", Kind: "cycle",
		Cycle:    &stateport.AssistCycleChange{Operation: "exec", Generation: 1, NativeUID: r.Origin.NativeUID()},
		Revision: r.Revision, Argv: []string{"fix"}, TimeoutS: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: r.ID, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	return r
}

func assertFreshPatchOrigin(t *testing.T, r stateport.Run, oldID string) {
	t.Helper()
	if r.ID == oldID || r.Origin.HasAssistance() || r.Origin.AssistRequested || r.Origin.RerunOf != "" || len(r.Origin.ResumePlan) != 0 {
		t.Fatal("patch push inherited assistance or resume origin", r.Origin)
	}
}

func assertFreshPatchSource(t *testing.T, r stateport.Run, fixed string) {
	t.Helper()
	if r.CommitSHA == nil || *r.CommitSHA != fixed || r.Admission.CommitSHA != fixed || len(r.Admission.SourceBindings) != 1 || r.Admission.SourceBindings[0].Revision.Commit != fixed {
		t.Fatal("fresh full admission lost exact F source", r)
	}
}

func assertNoAssistPatch(t *testing.T, history model.AssistHistory) {
	t.Helper()
	if history.Count != 0 || len(history.Cycles) != 0 || history.Patch.Digest != "" || (history.Patch.State != "" && history.Patch.State != "none") {
		t.Fatal("patch push inherited cycles or patch metadata", history)
	}
}

func acceptPatchPush(t *testing.T, f *fixture, fixed string) stateport.Run {
	t.Helper()
	push := update()
	push.ID, push.ObjectSHA, push.CommitSHA = "patch-push", fixed, fixed
	push.Run = true
	d, err := f.s.Decide(t.Context(), push)
	if err != nil || d.Action != "run" || d.Request.Assist != nil && *d.Request.Assist {
		t.Fatal("patch push did not enter full ordinary admission", d, err)
	}
	const id = "abcdef01000000000000000000000003"
	v := ownerAdmission(t, id, d.Request).View()
	v.SourceBindings = []sourcecontract.Binding{{Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}, Revision: sourcecontract.Revision{Repository: repository, Commit: fixed}}}
	prepared, err := admissioncontract.Seal(v)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := f.s.Accept(t.Context(), stateport.BatchAcceptance{ReceiveID: push.ID, Repository: repository, Actor: caller(), Runs: []stateport.Acceptance{{Request: d.Request, Prepared: prepared}}})
	if err != nil || len(accepted.Runs) != 1 {
		t.Fatal("patch push was not independently accepted", accepted, err)
	}
	f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		return gitport.Ref{Name: ref, ObjectSHA: fixed, CommitSHA: fixed}, nil
	}
	return accepted.Runs[0]
}

func refusePatchPromotion(t *testing.T, f *fixture, sha string, code publicerr.Code) {
	t.Helper()
	call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: sha})
	if err == nil {
		_, err = call(t.Context())
	}
	requireCode(t, err, code)
	if len(f.store.native.PublicationValues()) != 0 {
		t.Fatal("non-evidence run published")
	}
}
