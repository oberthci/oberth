package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

type purgeSQLTestFault string

func (e purgeSQLTestFault) Error() string { return string(e) }

const errPurgeSQLFault purgeSQLTestFault = "injected transaction fault"

func purgeSQLPoints() []string {
	return []string{
		"handoff.before-acquire", "handoff.after-acquire", "handoff.before-update", "handoff.after-update", "handoff.after-commit",
		"begin.before-acquire", "begin.after-acquire", "begin.before-protection", "begin.after-protection", "begin.before-insert", "begin.after-insert",
		"logs.purge.begin.before-audit", "logs.purge.begin.after-audit", "logs.purge.begin.before-commit", "logs.purge.begin.after-commit",
		"removal.before-acquire", "removal.after-acquire", "removal.before-update", "removal.after-update", "removal.after-commit",
		"finish.before-acquire", "finish.after-acquire", "finish.before-update", "finish.after-update",
		"logs.purge.finish.before-audit", "logs.purge.finish.after-audit", "logs.purge.finish.before-commit", "logs.purge.finish.after-commit",
	}
}

type purgeCrashRequest struct {
	Database, Directory, Point string
	Snapshot                   logcontract.ArchiveSnapshot
	Progress                   logcontract.ArchiveRemoval
}

func applyPurgeCrashRequest(ctx context.Context, s *Store, q purgeCrashRequest) error {
	a := stateport.Action{Actor: "operator", Reason: "retention"}
	switch {
	case strings.HasPrefix(q.Point, "handoff."):
		return s.CommitArchive(ctx, "run", q.Snapshot.Proof)
	case strings.HasPrefix(q.Point, "begin.") || strings.HasPrefix(q.Point, "logs.purge.begin."):
		return s.BeginArchivePurge(ctx, a, ArchiveTransfer{"run", "receipt", q.Snapshot})
	case strings.HasPrefix(q.Point, "removal."):
		return s.RecordArchiveRemoval(ctx, "run", "receipt", q.Progress)
	default:
		return s.FinishPurge(ctx, a, "run", "receipt")
	}
}

func TestPurgeCrashMatrix(t *testing.T) {
	if request := os.Getenv("OBERTH_PURGE_SQL_CHILD"); request != "" {
		data, err := os.ReadFile(request)
		requireOK(t, err)
		var q purgeCrashRequest
		requireOK(t, json.Unmarshal(data, &q))
		s, err := Open(t.Context(), q.Database, testOptions())
		requireOK(t, err)
		s.purgeFault = func(point string) error {
			if point == q.Point {
				os.Exit(91)
			}
			return nil
		}
		_ = applyPurgeCrashRequest(t.Context(), s, q)
		t.Fatal("process missed transaction crash boundary", q.Point)
	}
	for _, point := range purgeSQLPoints() {
		for _, mode := range []string{"io-error", "process-death"} {
			t.Run(point+"/"+mode, func(t *testing.T) {
				checkPurgeSQLCrash(t, point, mode)
			})
		}
	}
}

func TestPurgeFinishRequiresKnownDurableRemoval(t *testing.T) {
	for _, progress := range []logcontract.ArchiveRemoval{{}, {RemainingKnown: true}, {DirectorySynced: true}, {DirectorySynced: true, RemainingKnown: true, BodyRemaining: true}, {RemainingKnown: true, Reason: "storage failed"}} {
		f := newPurgeComposition(t, false, false, false)
		snapshot := f.transfer(t)
		_ = f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", progress)
		if err := f.db.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, "run", "receipt"); err == nil {
			t.Fatal("finish accepted unsynced/unknown names", progress)
		} else if p := publicerr.Classify(err); p.Reason() != "purge is awaiting reconciliation" || p.Remedy() != "Repeat the same purge command after storage recovers." {
			t.Fatal("unsynced finish did not request reconciliation", err)
		}
		state, err := f.db.ArchiveState(t.Context(), "run")
		requireOK(t, err)
		if state.Completed || !reflect.DeepEqual(snapshot, *state.Snapshot) {
			t.Fatal("refused finish changed ownership")
		}
	}
}

func checkPurgeSQLCrash(t *testing.T, point, mode string) {
	t.Helper()
	f, q := preparePurgeSQLCrash(t, point)
	records := purgeRetainedRecords(t, f.db)
	audits, _, err := f.db.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	executePurgeSQLCrash(t, &f, q, mode)
	got, err := f.db.ArchiveState(t.Context(), "run")
	requireOK(t, err)
	assertPurgeCrashRecords(t, f, q, records)
	assertPurgeCommitBoundary(t, f, q, got)
	assertPurgeCrashAudit(t, f, audits, strings.HasSuffix(point, "after-commit"))
	if got.Snapshot == nil {
		f.transfer(t)
	}
	f.finish(t)
	end, err := f.db.ArchiveState(t.Context(), "run")
	requireOK(t, err)
	if !end.Completed || !reflect.DeepEqual(q.Snapshot, *end.Snapshot) {
		t.Fatal("replay lost immutable snapshot")
	}
	head := independentHead(t, f.db.readers)
	f.finish(t)
	if head != independentHead(t, f.db.readers) {
		t.Fatal("replay duplicated completion")
	}
}

func preparePurgeSQLCrash(t *testing.T, point string) (purgeComposition, purgeCrashRequest) {
	t.Helper()
	f := newPurgeComposition(t, false, false, false)
	p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
	requireOK(t, err)
	q := purgeCrashRequest{Database: f.db.path, Directory: f.directory, Point: point, Snapshot: p.Snapshot}
	_, err = p.Resolve(t.Context())
	requireOK(t, err)
	if strings.HasPrefix(point, "handoff.") {
		execute(t, f.db.writer, `UPDATE runs SET archive_handoff='' WHERE id='run'`)
	} else if strings.HasPrefix(point, "removal.") || strings.Contains(point, "finish.") {
		f.transfer(t)
		q.Progress, err = f.logs.Purge(t.Context(), f.run.ID)
		requireOK(t, err)
		if !strings.HasPrefix(point, "removal.") {
			requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", q.Progress))
		}
	}
	return f, q
}

func executePurgeSQLCrash(t *testing.T, f *purgeComposition, q purgeCrashRequest, mode string) {
	t.Helper()
	if mode == "io-error" {
		hit := false
		f.db.purgeFault = func(point string) error {
			if point == q.Point {
				hit = true
				return errPurgeSQLFault
			}
			return nil
		}
		err := applyPurgeCrashRequest(t.Context(), f.db, q)
		f.db.purgeFault = nil
		if !hit || !errors.Is(err, errPurgeSQLFault) {
			t.Fatal("transaction fault was not reached", hit, err)
		}
		return
	}
	requireOK(t, f.logs.Close())
	requireOK(t, f.db.Close())
	request := filepath.Join(t.TempDir(), "request.json")
	data, err := json.Marshal(q)
	requireOK(t, err)
	requireOK(t, os.WriteFile(request, data, 0600))
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPurgeCrashMatrix$", "-test.timeout=30s")
	child.Env = append(os.Environ(), "OBERTH_PURGE_SQL_CHILD="+request)
	body, err := child.CombinedOutput()
	var status *exec.ExitError
	if !errors.As(err, &status) || status.ExitCode() != 91 {
		t.Fatal("child missed boundary", err, string(body))
	}
	f.db, err = Open(t.Context(), q.Database, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { _ = f.db.Close() })
	f.logs, err = runlog.Open(t.Context(), f.directory, 4096)
	requireOK(t, err)
	t.Cleanup(func() { _ = f.logs.Close() })
	f.logs.BindArchiveOwner(f.db)
}

func assertPurgeCrashRecords(t *testing.T, f purgeComposition, q purgeCrashRequest, records map[string]string) {
	t.Helper()
	if strings.HasPrefix(q.Point, "handoff.") {
		requireOK(t, f.db.CommitArchive(t.Context(), "run", q.Snapshot.Proof))
		delete(records, "runs")
		after := purgeRetainedRecords(t, f.db)
		delete(after, "runs")
		if !reflect.DeepEqual(records, after) {
			t.Fatal("handoff rewrote unrelated durable records")
		}
		run, err := f.db.Run(t.Context(), "run")
		requireOK(t, err)
		if !reflect.DeepEqual(f.run, run) {
			t.Fatal("handoff changed retained run evidence")
		}
	} else if !reflect.DeepEqual(records, purgeRetainedRecords(t, f.db)) {
		t.Fatal("crash changed retained durable records")
	}
}

func assertPurgeCommitBoundary(t *testing.T, f purgeComposition, q purgeCrashRequest, got logcontract.ArchiveState) {
	t.Helper()
	committed := strings.HasSuffix(q.Point, "after-commit")
	switch {
	case strings.HasPrefix(q.Point, "handoff."):
		if (got.Handoff != nil) != committed {
			t.Fatal("handoff commit boundary misclassified", got)
		}
	case strings.Contains(q.Point, "begin."):
		if (got.Snapshot != nil) != committed {
			t.Fatal("begin commit was not atomic", got)
		}
		if f.files(t)[0] != "archive bytes\n" {
			t.Fatal("SQL boundary deleted body")
		}
	case strings.Contains(q.Point, "finish."):
		if got.Completed != committed {
			t.Fatal("finish falsely completed", got)
		}
	}
}

func assertPurgeCrashAudit(t *testing.T, f purgeComposition, audits []model.AuditAction, committed bool) {
	t.Helper()
	after, _, err := f.db.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	if len(after) < len(audits) || !reflect.DeepEqual(audits, after[:len(audits)]) {
		t.Fatal("crash rewrote audit history")
	}
	if !committed && len(after) != len(audits) {
		t.Fatal("uncommitted audit survived")
	}
}
