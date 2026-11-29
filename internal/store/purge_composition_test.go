package store

import (
	"encoding/json"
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
	db        *Store
	logs      *runlog.Store
	run       stateport.Run
	input     stateport.Acceptance
	directory string
}

func newPurgeComposition(t *testing.T, assist, obligation, failed bool) purgeComposition {
	t.Helper()
	s := testStore(t)
	r, input := acceptedMode(t, s, "run", assist)
	a := stateport.Action{Actor: "operator"}
	requireOK(t, s.BindWorkflow(t.Context(), a, runBinding(r)))
	r, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if obligation {
		_, err := s.Cancel(t.Context(), a, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		requireOK(t, err)
		r, err = s.Run(t.Context(), r.ID)
		requireOK(t, err)
	}
	directory := t.TempDir()
	logs, err := runlog.Open(t.Context(), directory, 4096)
	requireOK(t, err)
	t.Cleanup(func() { _ = logs.Close() })
	logs.BindArchiveOwner(s)
	entry := runlog.ContainerLog{NodeID: "node", Step: "build", PodUID: "pod", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := logs.Reserve(t.Context(), r.ID, entry)
	requireOK(t, err)
	requireOK(t, reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("archive bytes\n")), Complete: true}))
	for _, success := range []bool{false, true} {
		requireOK(t, logs.RecordInfrastructure(t.Context(), runlog.InfrastructureReceipt{RunID: r.ID, WorkflowUID: "uid", NodeID: "node", Step: "build", PodUID: "pod", Kind: "source", Delivered: success}))
	}
	status := stepmodel.RunPassed
	if failed {
		status = stepmodel.RunFailed
	}
	requireOK(t, s.Finish(t.Context(), a, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}))
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !assist {
		requireOK(t, logs.CompleteArchive(t.Context(), r.ID, "uid", false))
	}
	return purgeComposition{s, logs, r, input, directory}
}

func (f purgeComposition) files(t *testing.T) [2]string {
	t.Helper()
	var out [2]string
	for i, suffix := range []string{".log", ".index.json"} {
		data, err := os.ReadFile(filepath.Join(f.directory, f.run.ID+suffix))
		requireOK(t, err)
		out[i] = string(data)
	}
	return out
}

// Compare every durable record except the purge protocol and its appended
// audits. Existing audits are compared as a complete immutable prefix.
func purgeRetainedRecords(t *testing.T, s *Store) map[string]string {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT IN ('purge','audit','audit_head') ORDER BY name`)
	requireOK(t, err)
	var tables []string
	for rows.Next() {
		var name string
		requireOK(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	requireOK(t, rows.Close())
	out := map[string]string{}
	for _, table := range tables {
		query := `SELECT * FROM "` + table + `" ORDER BY rowid`
		r, err := s.readers.QueryContext(t.Context(), query)
		requireOK(t, err)
		columns, err := r.Columns()
		requireOK(t, err)
		var records [][]any
		for r.Next() {
			values := make([]any, len(columns))
			targets := make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			requireOK(t, r.Scan(targets...))
			records = append(records, values)
		}
		requireOK(t, r.Err())
		requireOK(t, r.Close())
		out[table] = encode(records)
	}
	return out
}

func (f purgeComposition) transfer(t *testing.T) logcontract.ArchiveSnapshot {
	t.Helper()
	p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
	requireOK(t, err)
	err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator", Reason: "retention"}, ArchiveTransfer{f.run.ID, "receipt", p.Snapshot})
	confirmed, lookup := p.Resolve(t.Context())
	requireOK(t, err)
	requireOK(t, lookup)
	if !confirmed {
		t.Fatal("transfer not confirmed")
	}
	return p.Snapshot
}

func (f purgeComposition) finish(t *testing.T) {
	t.Helper()
	state, err := f.db.ArchiveState(t.Context(), f.run.ID)
	requireOK(t, err)
	if state.Completed {
		_, err := f.logs.Purge(t.Context(), f.run.ID)
		requireOK(t, err)
		requireOK(t, f.db.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, f.run.ID, "receipt"))
		return
	}
	progress, err := f.logs.Purge(t.Context(), f.run.ID)
	requireOK(t, err)
	if !progress.DirectorySynced {
		t.Fatal("removal did not sync directory")
	}
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), f.run.ID, "receipt", progress))
	requireOK(t, f.db.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, f.run.ID, "receipt"))
}

func TestPurgeProtectionOrdering(t *testing.T) {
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
	requireOK(t, protect())
	files := f.files(t)
	records := purgeRetainedRecords(t, f.db)
	head := independentHead(t, f.db.readers)
	p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
	if err == nil {
		err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{f.run.ID, "receipt", p.Snapshot})
		_, lookup := p.Resolve(t.Context())
		requireOK(t, lookup)
	}
	if err == nil {
		t.Fatal("protection winner allowed transfer")
	}
	if _, err := f.logs.Purge(t.Context(), f.run.ID); err == nil {
		t.Fatal("protection winner lost bytes")
	}
	if f.files(t) != files || !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) || head != independentHead(t, f.db.readers) {
		t.Fatal("refused purge mutated evidence")
	}
}

func checkPurgeWinner(t *testing.T, f purgeComposition, protect func() error) {
	t.Helper()
	files := f.files(t)
	snapshot := f.transfer(t)
	records := purgeRetainedRecords(t, f.db)
	head := independentHead(t, f.db.readers)
	if err := protect(); err == nil {
		t.Fatal("purge winner admitted protection")
	}
	if head != independentHead(t, f.db.readers) || !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) || f.files(t) != files {
		t.Fatal("refused protection mutated evidence")
	}
	f.finish(t)
	assertCompletedComposition(t, f, snapshot, records)
	head = independentHead(t, f.db.readers)
	f.finish(t)
	if head != independentHead(t, f.db.readers) {
		t.Fatal("repeat duplicated audit")
	}
}

func assertCompletedComposition(t *testing.T, f purgeComposition, snapshot logcontract.ArchiveSnapshot, records map[string]string) {
	t.Helper()
	state, err := f.db.ArchiveState(t.Context(), f.run.ID)
	requireOK(t, err)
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
		return carriedResumeProtection(t, f)
	case "resume":
		input := reacceptance(t, f.input, "successor")
		plan := nativebinding.ResumePlan{UID: "uid", ResourceVersion: "7", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: r.Origin.WorkflowName, Labels: map[string]string{nativebinding.RunLabel: "successor"}}}}
		body, err := json.Marshal(plan)
		requireOK(t, err)
		input.Resume = &model.RunOrigin{ResumedFrom: r.ID, ResumeUID: "uid", WorkflowName: r.Origin.WorkflowName, Assisted: true, ResumePlan: body}
		return func() error { _, err := acceptForTest(t.Context(), s, input); return err }
	case "reopen":
		return func() error { return f.logs.Append(t.Context(), r.ID, []byte{}) }
	}
	t.Fatal("unknown protection", kind)
	return nil
}

func TestPurgeHoldsObligationsAndLateCreators(t *testing.T) {
	for _, kind := range []string{"hold", "obligation"} {
		t.Run(kind, func(t *testing.T) {
			f := newPurgeComposition(t, kind == "hold", kind == "obligation", false)
			files := f.files(t)
			records := purgeRetainedRecords(t, f.db)
			p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
			if err == nil {
				err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{f.run.ID, "receipt", p.Snapshot})
				_, lookup := p.Resolve(t.Context())
				requireOK(t, lookup)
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
	requireCode(t, err, publicerr.Conflict)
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
			_, err := f.db.writer.ExecContext(t.Context(), `UPDATE runs SET origin=? WHERE id='run'`, encode(origin))
			requireOK(t, err)
			files := f.files(t)
			records := purgeRetainedRecords(t, f.db)
			p, err := f.logs.PrepareArchive(t.Context(), "run")
			requireOK(t, err)
			err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{"run", "receipt", p.Snapshot})
			_, lookup := p.Resolve(t.Context())
			requireOK(t, lookup)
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
	requireOK(t, err)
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
		begun <- f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{"run", "receipt", p.Snapshot})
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
		origin := f.run.Origin
		origin.AssistRequested = true
		_, err := f.db.writer.ExecContext(t.Context(), `UPDATE runs SET origin=? WHERE id='run'`, encode(origin))
		return err
	})
}

func TestPurgeStaleGenerationKeepsFiles(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	files := f.files(t)
	p, err := f.logs.PrepareArchive(t.Context(), "run")
	requireOK(t, err)
	_, err = f.db.ReopenArchive(t.Context(), "run")
	requireOK(t, err)
	err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{"run", "receipt", p.Snapshot})
	_, lookup := p.Resolve(t.Context())
	requireOK(t, lookup)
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
	requireOK(t, err)
	requireOK(t, f.db.PreparePublication(t.Context(), stateport.Action{Actor: "operator"}, publicationIntent(f.run)))
	after, err := f.db.Run(t.Context(), "run")
	requireOK(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("post-purge publication rewrote execution evidence")
	}
	state, err := f.db.ArchiveState(t.Context(), "run")
	requireOK(t, err)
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
	requireOK(t, compositionProtection(t, f, "resume")())
	child, err := f.db.Run(t.Context(), "successor")
	requireOK(t, err)
	requireOK(t, f.db.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: child.ID, Revision: child.Revision, Status: stepmodel.RunFailed}))
	requireOK(t, f.logs.CompleteArchive(t.Context(), child.ID, "uid", true))
	child, err = f.db.Run(t.Context(), child.ID)
	requireOK(t, err)
	input := reacceptance(t, f.input, "grandchild")
	plan := nativebinding.ResumePlan{UID: "uid", ResourceVersion: "8", Workflow: &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: child.Origin.WorkflowName, Labels: map[string]string{nativebinding.RunLabel: "grandchild"}}}}
	body, err := json.Marshal(plan)
	requireOK(t, err)
	input.Resume = &model.RunOrigin{ResumedFrom: child.ID, ResumeUID: "uid", WorkflowName: child.Origin.WorkflowName, Assisted: true, ResumePlan: body}
	return func() error { _, err := acceptForTest(t.Context(), f.db, input); return err }
}

func TestPurgeReopenedDescendantProtectsAncestor(t *testing.T) {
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
