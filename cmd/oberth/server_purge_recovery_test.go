package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

type unavailableTransferLookup struct {
	*store.Store
	reads       int
	failure     error
	beforeBegin func()
}

func (o *unavailableTransferLookup) ArchiveState(ctx context.Context, id string) (logcontract.ArchiveState, error) {
	o.reads++
	if o.reads == 2 {
		return logcontract.ArchiveState{}, o.failure
	}
	if o.reads == 1 && o.beforeBegin != nil {
		o.beforeBegin()
	}
	return o.Store.ArchiveState(ctx, id)
}

func TestPurgeCommandRecoversUnavailableTransfer(t *testing.T) {
	for _, absent := range []bool{false, true} {
		for name, failure := range map[string]error{"unavailable": errors.New("SQL unavailable"), "cancelled": context.Canceled, "timeout": context.DeadlineExceeded} {
			t.Run(name+"/absent="+map[bool]string{false: "false", true: "true"}[absent], func(t *testing.T) {
				checkPurgeCommandRecovery(t, absent, failure)
			})
		}
	}
}

func checkPurgeCommandRecovery(t *testing.T, absent bool, failure error) {
	t.Helper()
	f, _ := archiveTransferFixture(t)
	owner := &unavailableTransferLookup{Store: f.o.c.store, failure: failure}
	f.o.c.logs.BindArchiveOwner(owner)
	logs := serverLogs{owner: f.o}
	action := stateport.Action{Actor: "operator", Reason: "recovery"}
	if absent {
		owner.beforeBegin = func() {
			p := model.Promotion{ID: "protect", Repo: f.run.Repo, SourceRunID: f.run.ID, SourceSHA: f.run.ObjectSHA, ResultSHA: f.run.ObjectSHA, Actor: action.Actor, Caller: actor.Actor{Identity: action.Actor}}
			archiveTestOK(t, f.o.c.store.PreparePromotion(t.Context(), action, p))
		}
	}
	before := purgeRecoveryFiles(t, f)
	err := logs.PreparePurge(t.Context(), f.run, action)
	if !errors.Is(err, failure) || owner.reads != 2 {
		t.Fatal("lookup failure not reached", owner.reads, err)
	}
	state, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if (state.Receipt == "") != absent {
		t.Fatal("unexpected begin outcome", state)
	}
	if err := f.o.c.logs.Append(t.Context(), f.run.ID, []byte("late")); err == nil {
		t.Fatal("unknown transfer released the target fence")
	}
	if absent {
		archiveTestOK(t, f.o.c.store.FinishPromotion(t.Context(), action, stateport.PromotionUpdate{ID: "protect", Revision: 1, Status: model.PromotionFailed}))
	}
	err = logs.PreparePurge(t.Context(), f.run, action)
	if publicerr.Classify(err).Reason() != archiveRemovalPendingReason {
		t.Fatal("same command did not reconcile transfer", err)
	}
	if after := purgeRecoveryFiles(t, f); before != after {
		t.Fatal("recovery changed retained archive files")
	}
	completeUnrelatedArchive(t, f)
}

func purgeRecoveryFiles(t *testing.T, f deliveryFixture) [2]string {
	t.Helper()
	var out [2]string
	for i, suffix := range []string{".log", ".index.json"} {
		body, err := os.ReadFile(filepath.Join(f.logDir, f.run.ID+suffix))
		archiveTestOK(t, err)
		out[i] = string(body)
	}
	return out
}

func completeUnrelatedArchive(t *testing.T, f deliveryFixture) {
	t.Helper()
	id := archiveOtherRun(t, f)
	r, err := f.o.c.store.Run(t.Context(), id)
	archiveTestOK(t, err)
	binding := nativebinding.RunBinding{RunID: id, RepositoryID: r.RepositoryID, Workflow: nativebinding.Object{Namespace: "runs", Name: "other-workflow", UID: "other-uid"}, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest}
	archiveTestOK(t, f.o.c.store.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, binding))
	r, err = f.o.c.store.Run(t.Context(), id)
	archiveTestOK(t, err)
	archiveTestOK(t, f.o.c.store.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: id, Revision: r.Revision, Status: stepmodel.RunPassed}))
	archiveTestOK(t, f.o.c.logs.Append(t.Context(), id, []byte("unrelated output")))
	if err := f.o.c.logs.CompleteArchive(t.Context(), id, "other-uid", false); err != nil {
		t.Fatal("recovered command strands unrelated native handoff", err)
	}
}
