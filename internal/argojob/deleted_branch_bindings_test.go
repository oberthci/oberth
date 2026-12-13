package argojob_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func deletionOfRun(r stateport.Run) stateport.BranchDeletion {
	request := requestForProgress()
	request.ReceiveID, request.Repo, request.Ref = "delete-binding", r.Repo, r.Ref
	request.PreviousSHA, request.ObjectSHA, request.CommitSHA = r.ObjectSHA, "", nil
	return stateport.BranchDeletion{Request: request, Publication: model.Publication{ID: "delete-binding", Repo: r.Repo, Ref: r.Ref, Actor: request.Actor.Identity, PreviousSHA: new(r.ObjectSHA)}}
}

func TestDeletedBranchRestartStopsResumedBinding(t *testing.T) {
	s, in, native, pods := resumeRecoveryFixture(t)
	c := resumeRecoveryConfig(s, native, pods)
	compositionOK(t, argojob.New(c).ApplyResume(t.Context(), in.RunID))
	r, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	_, err = s.AcceptBatch(t.Context(), deletionBatch(deletionOfRun(r)))
	compositionOK(t, err)
	c.Cache = &fake.Cache{WorkflowObject: native.Object}
	e := argojob.New(c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), native.Object.Name)
	if !native.Object.Spec.Shutdown.Enabled() || native.Posts != 0 {
		t.Fatal("deleted resumed run stayed live or submitted again", native.Object.Spec.Shutdown, native.Posts)
	}
}

func TestDeletedBranchRestartStopsScheduledBinding(t *testing.T) {
	f := newChildFixture(t)
	compositionOK(t, f.executor().RecordChildForTest(t.Context(), f.child))
	r, err := f.s.Run(t.Context(), f.child.Name)
	compositionOK(t, err)
	_, err = f.s.AcceptBatch(t.Context(), deletionBatch(deletionOfRun(r)))
	compositionOK(t, err)
	c := f.executorConfig()
	c.Reporter = &reportSpy{}
	e := argojob.New(c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), f.child.Name)
	if !c.Workflows.(*fake.Workflows).Object.Spec.Shutdown.Enabled() {
		t.Fatal("deleted scheduled run was treated as already collected")
	}
}
