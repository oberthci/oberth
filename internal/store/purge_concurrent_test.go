package store

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"reflect"
	"testing"
)

func TestPurgeProtectionConcurrentWinners(t *testing.T) {
	for _, kind := range []string{"publication", "retry", "promotion", "release", "link", "resume", "carried-resume"} {
		for _, winner := range []string{"protection", "purge"} {
			t.Run(kind+"/"+winner, func(t *testing.T) {
				checkPurgeConcurrentWinner(t, kind, winner)
			})
		}
	}
}
func checkPurgeConcurrentWinner(t *testing.T, kind string, winner string) {
	t.Helper()

	f := newPurgeStateFixture(t, kind == "resume" || kind == "carried-resume")
	protect := purgeStateProtection(t, f, kind)
	records := purgeRetainedRecords(t, f.db)
	snapshot := f.snapshot
	paused, release := make(chan struct{}), make(chan struct{})
	point := "begin.before-acquire"
	if winner == "purge" {
		point = "begin.after-insert"
	}
	f.db.purgeFault = func(at string) error {
		if at == point {
			close(paused)
			<-release
		}
		return nil
	}
	begun := make(chan error, 1)
	go func() {
		begun <- f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{"run", "receipt", snapshot})
	}()
	<-paused
	var protectionErr error
	if winner == "protection" {
		protectionErr = protect()
		close(release)
	} else {
		started := make(chan struct{})
		protected := make(chan error, 1)
		go func() { close(started); protected <- protect() }()
		<-started
		close(release)
		protectionErr = <-protected
	}
	beginErr := <-begun
	f.db.purgeFault = nil
	state, err := f.db.ArchiveState(t.Context(), "run")
	confirmed := state.Receipt != ""
	requireOK(t, err)
	if winner == "protection" {
		requireOK(t, protectionErr)
		if beginErr == nil || confirmed {
			t.Fatal("protection lost SQL ordering")
		}
	} else {
		requireOK(t, beginErr)
		if protectionErr == nil || !confirmed {
			t.Fatal("protection crossed committed transfer")
		}
	}
	if winner == "purge" {
		if !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) {
			t.Fatal("concurrent protection race altered retained records")
		}
		f.finish(t)
	}

}

func purgeStateProtection(t *testing.T, f purgeStateFixture, kind string) func() error {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	s, r := f.db, f.run
	switch kind {
	case "publication", "release":
		p := publicationIntent(r)
		if kind == "release" {
			p.Publication.Release = &model.ReleaseReceipt{Tag: "refs/tags/v1", CommitSHA: *r.CommitSHA, RunID: r.ID, PublicationID: p.Publication.ID}
		}
		return func() error { return s.PreparePublication(t.Context(), a, p) }
	case "retry", "promotion":
		return purgeProtectionCreator(t, s, r, kind)
	case "link":
		otherInput := reacceptance(t, f.input, "other")
		other, err := acceptForTest(t.Context(), s, otherInput)
		requireOK(t, err)
		p := model.Promotion{ID: "promotion", Repo: r.Repo, SourceRunID: other.ID, SourceSHA: r.ObjectSHA, ResultSHA: r.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
		requireOK(t, s.PreparePromotion(t.Context(), a, p))
		return func() error {
			return s.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, RunID: r.ID, Status: model.PromotionPending})
		}
	case "carried-resume":
		return purgeStateCarriedResume(t, f)
	case "resume":
		input := reacceptance(t, f.input, "successor")
		plan := nativebinding.ResumePlan{UID: "uid", ResourceVersion: "7", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: r.Origin.WorkflowName, Labels: map[string]string{nativebinding.RunLabel: "successor"}}}}
		body, err := json.Marshal(plan)
		requireOK(t, err)
		input.Resume = &model.RunOrigin{ResumedFrom: r.ID, ResumeUID: "uid", WorkflowName: r.Origin.WorkflowName, Assisted: true, ResumePlan: body}
		return func() error { _, err := acceptForTest(t.Context(), s, input); return err }
	case "reopen":
		return func() error { _, err := f.db.ReopenArchive(t.Context(), r.ID); return err }
	}
	t.Fatal("unknown protection", kind)
	return nil
}

func purgeStateCarriedResume(t *testing.T, f purgeStateFixture) func() error {
	t.Helper()
	requireOK(t, purgeStateProtection(t, f, "resume")())
	child, err := f.db.Run(t.Context(), "successor")
	requireOK(t, err)
	generation, err := f.db.ReopenArchive(t.Context(), child.ID)
	requireOK(t, err)
	requireOK(t, f.db.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: child.ID, Revision: child.Revision, Status: stepmodel.RunFailed}))
	proof := f.snapshot.Proof
	proof.Generation, proof.Empty, proof.Body = generation, true, logcontract.ArchiveFile{}
	requireOK(t, f.db.CommitArchive(t.Context(), child.ID, proof))
	child, err = f.db.Run(t.Context(), child.ID)
	requireOK(t, err)
	input := reacceptance(t, f.input, "grandchild")
	plan := nativebinding.ResumePlan{UID: "uid", ResourceVersion: "8", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: child.Origin.WorkflowName, Labels: map[string]string{nativebinding.RunLabel: "grandchild"}}}}
	body, err := json.Marshal(plan)
	requireOK(t, err)
	input.Resume = &model.RunOrigin{ResumedFrom: child.ID, ResumeUID: "uid", WorkflowName: child.Origin.WorkflowName, Assisted: true, ResumePlan: body}
	return func() error { _, err := acceptForTest(t.Context(), f.db, input); return err }
}
