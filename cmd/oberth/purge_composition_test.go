package main

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/store"
	purgefixture "github.com/oberthci/oberth/internal/store/storetest"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type purgeComposition struct {
	db        *purgeDatabase
	logs      *runlog.Store
	run       stateport.Run
	input     stateport.Acceptance
	directory string
}

func newPurgeComposition(t *testing.T, assist, obligation, failed bool) purgeComposition {
	t.Helper()
	s := newPurgeDatabase(t)
	r, input := purgeAccepted(t, s, "run", assist)
	a := stateport.Action{Actor: "operator"}
	archiveTestOK(t, s.BindWorkflow(t.Context(), a, purgeRunBinding(r)))
	r, err := s.Run(t.Context(), r.ID)
	archiveTestOK(t, err)
	if obligation {
		_, err := s.Cancel(t.Context(), a, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		archiveTestOK(t, err)
		r, err = s.Run(t.Context(), r.ID)
		archiveTestOK(t, err)
	}
	directory := t.TempDir()
	logs, err := runlog.Open(t.Context(), directory, 4096)
	archiveTestOK(t, err)
	t.Cleanup(func() { _ = logs.Close() })
	logs.BindArchiveOwner(s)
	entry := runlog.ContainerLog{NodeID: "node", Step: "build", PodUID: "pod", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := logs.Reserve(t.Context(), r.ID, entry)
	archiveTestOK(t, err)
	archiveTestOK(t, reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("archive bytes\n")), Complete: true}))
	for _, success := range []bool{false, true} {
		archiveTestOK(t, logs.RecordInfrastructure(t.Context(), runlog.InfrastructureReceipt{RunID: r.ID, WorkflowUID: "uid", NodeID: "node", Step: "build", PodUID: "pod", Kind: "source", Delivered: success}))
	}
	status := stepmodel.RunPassed
	if failed {
		status = stepmodel.RunFailed
	}
	archiveTestOK(t, s.Finish(t.Context(), a, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}))
	r, err = s.Run(t.Context(), r.ID)
	archiveTestOK(t, err)
	if !assist {
		archiveTestOK(t, logs.CompleteArchive(t.Context(), r.ID, "uid", false))
	}
	return purgeComposition{s, logs, r, input, directory}
}

func (f purgeComposition) files(t *testing.T) [2]string {
	t.Helper()
	var out [2]string
	for i, suffix := range []string{".log", ".index.json"} {
		data, err := os.ReadFile(filepath.Join(f.directory, f.run.ID+suffix))
		archiveTestOK(t, err)
		out[i] = string(data)
	}
	return out
}

// Compare every durable record except the purge protocol and its appended
// audits. Existing audits are compared as a complete immutable prefix.
func purgeRetainedRecords(t *testing.T, s *purgeDatabase) map[string]string {
	t.Helper()
	return purgefixture.RetainedArchiveRecords(t, s.sql)
}

func (f purgeComposition) transfer(t *testing.T) logcontract.ArchiveSnapshot {
	t.Helper()
	p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator", Reason: "retention"}, store.ArchiveTransfer{RunID: f.run.ID, Receipt: "receipt", Snapshot: p.Snapshot})
	confirmed, lookup := p.Resolve(t.Context())
	archiveTestOK(t, err)
	archiveTestOK(t, lookup)
	if !confirmed {
		t.Fatal("transfer not confirmed")
	}
	return p.Snapshot
}

func (f purgeComposition) finish(t *testing.T) {
	t.Helper()
	state, err := f.db.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if state.Completed {
		_, err := f.logs.Purge(t.Context(), f.run.ID)
		archiveTestOK(t, err)
		archiveTestOK(t, f.db.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, f.run.ID, "receipt"))
		return
	}
	progress, err := f.logs.Purge(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if !progress.DirectorySynced {
		t.Fatal("removal did not sync directory")
	}
	archiveTestOK(t, f.db.RecordArchiveRemoval(t.Context(), f.run.ID, "receipt", progress))
	archiveTestOK(t, f.db.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, f.run.ID, "receipt"))
}

func TestPurgeProtectionOrdering(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"publication", "retry", "promotion", "release", "link", "resume", "carried-resume", "reopen"} {
		for _, winner := range []string{"protection", "purge"} {
			t.Run(kind+"/"+winner, func(t *testing.T) {
				f := newPurgeComposition(t, false, false, kind == "resume" || kind == "carried-resume")
				protect := compositionProtection(t, f, kind)
				if winner == "protection" {
					checkProtectionWinner(t, f, protect)
				} else {
					checkPurgeWinner(t, f, protect)
				}
			})
		}
	}
}

func checkProtectionWinner(t *testing.T, f purgeComposition, protect func() error) {
	t.Helper()
	archiveTestOK(t, protect())
	files := f.files(t)
	records := purgeRetainedRecords(t, f.db)
	head := purgeAuditHead(t, f.db.sql)
	p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
	if err == nil {
		err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: f.run.ID, Receipt: "receipt", Snapshot: p.Snapshot})
		_, lookup := p.Resolve(t.Context())
		archiveTestOK(t, lookup)
	}
	if err == nil {
		t.Fatal("protection winner allowed transfer")
	}
	if _, err := f.logs.Purge(t.Context(), f.run.ID); err == nil {
		t.Fatal("protection winner lost bytes")
	}
	if f.files(t) != files || !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) || head != purgeAuditHead(t, f.db.sql) {
		t.Fatal("refused purge mutated evidence")
	}
}

func checkPurgeWinner(t *testing.T, f purgeComposition, protect func() error) {
	t.Helper()
	files := f.files(t)
	snapshot := f.transfer(t)
	records := purgeRetainedRecords(t, f.db)
	head := purgeAuditHead(t, f.db.sql)
	if err := protect(); err == nil {
		t.Fatal("purge winner admitted protection")
	}
	if head != purgeAuditHead(t, f.db.sql) || !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) || f.files(t) != files {
		t.Fatal("refused protection mutated evidence")
	}
	f.finish(t)
	assertCompletedComposition(t, f, snapshot, records)
	head = purgeAuditHead(t, f.db.sql)
	f.finish(t)
	if head != purgeAuditHead(t, f.db.sql) {
		t.Fatal("repeat duplicated audit")
	}
}

func assertCompletedComposition(t *testing.T, f purgeComposition, snapshot logcontract.ArchiveSnapshot, records map[string]string) {
	t.Helper()
	state, err := f.db.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if !state.Completed || state.Snapshot == nil || !reflect.DeepEqual(snapshot, *state.Snapshot) || !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) {
		t.Fatal("purge changed retained facts")
	}
	for _, suffix := range []string{".log", ".index.json"} {
		if _, err := os.Lstat(filepath.Join(f.directory, f.run.ID+suffix)); !os.IsNotExist(err) {
			t.Fatal("owned name survived", err)
		}
	}
}

func compositionProtection(t *testing.T, f purgeComposition, kind string) func() error {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	s, r := f.db, f.run
	switch kind {
	case "publication", "release":
		p := purgePublicationIntent(r)
		if kind == "release" {
			p.Publication.Release = &model.ReleaseReceipt{Tag: "refs/tags/v1", CommitSHA: *r.CommitSHA, RunID: r.ID, PublicationID: p.Publication.ID}
		}
		return func() error { return s.PreparePublication(t.Context(), a, p) }
	case "retry", "promotion":
		return compositionProtectionCreator(t, s, r, kind)
	case "link":
		otherInput := purgeReacceptance(t, f.input, "other")
		other, err := purgeAccept(t.Context(), s, otherInput)
		archiveTestOK(t, err)
		p := model.Promotion{ID: "promotion", Repo: r.Repo, SourceRunID: other.ID, SourceSHA: r.ObjectSHA, ResultSHA: r.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
		archiveTestOK(t, s.PreparePromotion(t.Context(), a, p))
		return func() error {
			return s.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, RunID: r.ID, Status: model.PromotionPending})
		}
	case "carried-resume":
		return carriedResumeProtection(t, f)
	case "resume":
		input := purgeReacceptance(t, f.input, "successor")
		plan := nativebinding.ResumePlan{UID: "uid", ResourceVersion: "7", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: r.Origin.WorkflowName, Labels: map[string]string{nativebinding.RunLabel: "successor"}}}}
		body, err := json.Marshal(plan)
		archiveTestOK(t, err)
		input.Resume = &model.RunOrigin{ResumedFrom: r.ID, ResumeUID: "uid", WorkflowName: r.Origin.WorkflowName, Assisted: true, ResumePlan: body}
		return func() error { _, err := purgeAccept(t.Context(), s, input); return err }
	case "reopen":
		return func() error { return f.logs.Append(t.Context(), r.ID, []byte{}) }
	}
	t.Fatal("unknown protection", kind)
	return nil
}

func TestPurgeHoldsObligationsAndLateCreators(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"hold", "obligation"} {
		t.Run(kind, func(t *testing.T) {
			f := newPurgeComposition(t, kind == "hold", kind == "obligation", false)
			files := f.files(t)
			records := purgeRetainedRecords(t, f.db)
			p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
			if err == nil {
				err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: f.run.ID, Receipt: "receipt", Snapshot: p.Snapshot})
				_, lookup := p.Resolve(t.Context())
				archiveTestOK(t, lookup)
			}
			if err == nil {
				t.Fatal("hold or obligation lost protection")
			}
			if _, err = f.logs.Purge(t.Context(), f.run.ID); err == nil {
				t.Fatal("protected bytes removed")
			}
			if f.files(t) != files || !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) {
				t.Fatal("refusal changed protected facts")
			}
		})
	}
	f := newPurgeComposition(t, false, false, false)
	f.transfer(t)
	_, err := f.db.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: f.run.ID, Revision: f.run.Revision})
	purgeRequireCode(t, err, publicerr.Conflict)
	err = f.db.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: f.run.ID, Revision: f.run.Revision, Step: "build", Kind: "exec"})
	if err == nil {
		t.Fatal("terminal purge admitted a new hold")
	}
}

func TestPurgeUnknownPhysicalLineageKeepsBytes(t *testing.T) {
	for _, parent := range []string{"missing", "run"} {
		t.Run(parent, func(t *testing.T) {
			f := newPurgeComposition(t, false, false, false)
			origin := f.run.Origin
			origin.ResumedFrom = parent
			_, err := f.db.sql.ExecContext(t.Context(), `UPDATE runs SET origin=? WHERE id='run'`, purgeJSON(origin))
			archiveTestOK(t, err)
			files := f.files(t)
			records := purgeRetainedRecords(t, f.db)
			p, err := f.logs.PrepareArchive(t.Context(), "run")
			archiveTestOK(t, err)
			err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: "run", Receipt: "receipt", Snapshot: p.Snapshot})
			_, lookup := p.Resolve(t.Context())
			archiveTestOK(t, lookup)
			if err == nil {
				t.Fatal("unknown/cyclic lineage authorized destructive transfer")
			}
			if f.files(t) != files || !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) {
				t.Fatal("lineage refusal changed retained evidence")
			}
		})
	}
}

func TestPurgeProtectionConcurrentWinners(t *testing.T) {
	t.Parallel()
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

	f := newPurgeComposition(t, false, false, kind == "resume" || kind == "carried-resume")
	protect := compositionProtection(t, f, kind)
	files := f.files(t)
	p, err := f.logs.PrepareArchive(t.Context(), "run")
	archiveTestOK(t, err)
	paused, release := make(chan struct{}), make(chan struct{})
	point := "begin.before-acquire"
	if winner == "purge" {
		point = "begin.after-commit"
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
		begun <- f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: "run", Receipt: "receipt", Snapshot: p.Snapshot})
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
	confirmed, err := p.Resolve(t.Context())
	archiveTestOK(t, err)
	if winner == "protection" {
		archiveTestOK(t, protectionErr)
		if beginErr == nil || confirmed {
			t.Fatal("protection lost SQL ordering")
		}
	} else {
		archiveTestOK(t, beginErr)
		if protectionErr == nil || !confirmed {
			t.Fatal("protection crossed committed transfer")
		}
	}
	if files != f.files(t) {
		t.Fatal("concurrent protection race altered archive bytes")
	}
	if winner == "purge" {
		f.finish(t)
	}

}

func TestPurgeStoredHoldWinsBeforeBegin(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	checkProtectionWinner(t, f, func() error {
		_, err := f.db.sql.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES('run',1,'build','operator','native','node','pod',1,'2026-11-16T12:00:00Z','open')`)
		return err
	})
}

func TestPurgeStaleGenerationKeepsFiles(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	files := f.files(t)
	p, err := f.logs.PrepareArchive(t.Context(), "run")
	archiveTestOK(t, err)
	_, err = f.db.ReopenArchive(t.Context(), "run")
	archiveTestOK(t, err)
	err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: "run", Receipt: "receipt", Snapshot: p.Snapshot})
	_, lookup := p.Resolve(t.Context())
	archiveTestOK(t, lookup)
	if err == nil {
		t.Fatal("stale archive generation authorized transfer")
	}
	if f.files(t) != files {
		t.Fatal("stale generation changed files")
	}
}

func TestPurgeCompletedKeepsStructuredPublicationEvidence(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	snapshot := f.transfer(t)
	f.finish(t)
	before, err := f.db.Run(t.Context(), "run")
	archiveTestOK(t, err)
	archiveTestOK(t, f.db.PreparePublication(t.Context(), stateport.Action{Actor: "operator"}, purgePublicationIntent(f.run)))
	after, err := f.db.Run(t.Context(), "run")
	archiveTestOK(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("post-purge publication rewrote execution evidence")
	}
	state, err := f.db.ArchiveState(t.Context(), "run")
	archiveTestOK(t, err)
	if !state.Completed || !reflect.DeepEqual(snapshot, *state.Snapshot) {
		t.Fatal("post-purge publication rewrote purge evidence")
	}
	if err := f.logs.Append(t.Context(), "run", []byte("late")); err == nil {
		t.Fatal("publication reopened deleted physical archive")
	}
	if _, _, err := f.logs.Read(t.Context(), "run", runlog.ReadRequest{}); err == nil {
		t.Fatal("completed purge fabricated readable output")
	}
}

func carriedResumeProtection(t *testing.T, f purgeComposition) func() error {
	t.Helper()
	archiveTestOK(t, compositionProtection(t, f, "resume")())
	child, err := f.db.Run(t.Context(), "successor")
	archiveTestOK(t, err)
	archiveTestOK(t, f.db.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: child.ID, Revision: child.Revision, Status: stepmodel.RunFailed}))
	archiveTestOK(t, f.logs.CompleteArchive(t.Context(), child.ID, "uid", true))
	child, err = f.db.Run(t.Context(), child.ID)
	archiveTestOK(t, err)
	input := purgeReacceptance(t, f.input, "grandchild")
	plan := nativebinding.ResumePlan{UID: "uid", ResourceVersion: "8", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: child.Origin.WorkflowName, Labels: map[string]string{nativebinding.RunLabel: "grandchild"}}}}
	body, err := json.Marshal(plan)
	archiveTestOK(t, err)
	input.Resume = &model.RunOrigin{ResumedFrom: child.ID, ResumeUID: "uid", WorkflowName: child.Origin.WorkflowName, Assisted: true, ResumePlan: body}
	return func() error { _, err := purgeAccept(t.Context(), f.db, input); return err }
}

func TestPurgeReopenedDescendantProtectsAncestor(t *testing.T) {
	t.Parallel()
	for _, winner := range []string{"reopen", "purge"} {
		t.Run(winner, func(t *testing.T) {
			f := newPurgeComposition(t, false, false, true)
			_ = carriedResumeProtection(t, f)
			reopen := func() error { return f.logs.Append(t.Context(), "successor", nil) }
			if winner == "reopen" {
				checkProtectionWinner(t, f, reopen)
			} else {
				checkPurgeWinner(t, f, reopen)
			}
		})
	}
}

func TestPurgeUnsettledDescendantKeepsAncestorBytes(t *testing.T) {
	f := newPurgeComposition(t, false, false, true)
	checkProtectionWinner(t, f, func() error {
		if err := compositionProtection(t, f, "resume")(); err != nil {
			return err
		}
		child, err := f.db.Run(t.Context(), "successor")
		if err != nil {
			return err
		}
		return f.db.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: child.ID, Revision: child.Revision, Status: stepmodel.RunFailed})
	})
}
