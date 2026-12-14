package main

import (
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
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/store"
	purgefixture "github.com/oberthci/oberth/internal/store/storetest"
)

type purgeCrashRequest = purgefixture.PurgeCrashRequest

// C7 owns its private fault hook and step names. Its compiled test process
// executes SQL against this composition's real database, without a product API.
func purgeSQLHarness(t *testing.T) (string, []string) {
	t.Helper()
	binary := sharedTestProgram(t, "OBERTH_STORE_TEST")
	if binary == "" {
		binary = filepath.Join(t.TempDir(), "purge-store.test")
		build := exec.CommandContext(t.Context(), "go", "test", "-c", "-race", "-o", binary, "./internal/store")
		build.Dir = "../.."
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatal("build SQL crash harness", err, string(output))
		}
	}
	points := purgefixture.PurgeSQLPoints()
	if len(points) != 28 {
		t.Fatal("SQL crash matrix lost a boundary", len(points))
	}
	return binary, points
}

func sharedTestProgram(t *testing.T, name string) string {
	t.Helper()
	binary := os.Getenv(name)
	if binary != "" {
		if _, err := os.Stat(binary); err != nil {
			t.Fatalf("shared test program: %v", err)
		}
	}
	return binary
}

func TestPurgeCrashHarnessUsesSharedProgram(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_STORE_TEST", binary)
	t.Setenv("PATH", "")
	got, points := purgeSQLHarness(t)
	if got != binary || len(points) != 28 {
		t.Fatal("shared crash harness was not used", got, len(points))
	}
}

func TestPurgeCrashHarnessRejectsMissingSharedProgram(t *testing.T) {
	t.Parallel()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing.test")
	command := exec.CommandContext(t.Context(), binary, "-test.run=^TestPurgeCrashMatrix$")
	command.Env = append(os.Environ(), "OBERTH_STORE_TEST="+missing, "PATH=")
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "shared test program: stat "+missing) {
		t.Fatalf("missing shared program must refuse before compilation: %v\n%s", err, output)
	}
}

func TestPurgeCrashMatrix(t *testing.T) {
	t.Parallel()
	binary, points := purgeSQLHarness(t)
	for _, point := range points {
		for _, mode := range []string{"io-error", "process-death"} {
			t.Run(point+"/"+mode, func(t *testing.T) { t.Parallel(); checkPurgeSQLCrash(t, binary, point, mode) })
		}
	}
}

func checkPurgeSQLCrash(t *testing.T, binary, point, mode string) {
	t.Helper()
	f, q := preparePurgeSQLCrash(t, point)
	records := purgeRetainedRecords(t, f.db)
	audits, _, err := f.db.Audit(t.Context(), 0, 100)
	archiveTestOK(t, err)
	q.IOError = mode == "io-error"
	executePurgeSQLCrash(t, &f, binary, q)
	got, err := f.db.ArchiveState(t.Context(), "run")
	archiveTestOK(t, err)
	assertPurgeCrashRecords(t, f, q, records)
	assertPurgeCommitBoundary(t, f, q, got)
	assertPurgeCrashAudit(t, f, audits, strings.HasSuffix(point, "after-commit"))
	if got.Snapshot == nil {
		f.transfer(t)
	}
	f.finish(t)
	end, err := f.db.ArchiveState(t.Context(), "run")
	archiveTestOK(t, err)
	if !end.Completed || !reflect.DeepEqual(q.Snapshot, *end.Snapshot) {
		t.Fatal("replay lost immutable snapshot")
	}
	head := purgeAuditHead(t, f.db.sql)
	f.finish(t)
	if head != purgeAuditHead(t, f.db.sql) {
		t.Fatal("replay duplicated completion")
	}
}

func preparePurgeSQLCrash(t *testing.T, point string) (purgeComposition, purgeCrashRequest) {
	t.Helper()
	f := newPurgeComposition(t, false, false, false)
	p, err := f.logs.PrepareArchive(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	q := purgeCrashRequest{Database: f.db.path, Point: point, Snapshot: p.Snapshot}
	_, err = p.Resolve(t.Context())
	archiveTestOK(t, err)
	if strings.HasPrefix(point, "handoff.") {
		_, err := f.db.sql.ExecContext(t.Context(), `UPDATE runs SET archive_handoff='' WHERE id='run'`)
		archiveTestOK(t, err)
	} else if strings.HasPrefix(point, "removal.") || strings.Contains(point, "finish.") {
		f.transfer(t)
		q.Progress, err = f.logs.Purge(t.Context(), f.run.ID)
		archiveTestOK(t, err)
		if !strings.HasPrefix(point, "removal.") {
			archiveTestOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", q.Progress))
		}
	}
	return f, q
}

func executePurgeSQLCrash(t *testing.T, f *purgeComposition, binary string, q purgeCrashRequest) {
	t.Helper()
	archiveTestOK(t, f.logs.Close())
	archiveTestOK(t, f.db.Close())
	archiveTestOK(t, f.db.sql.Close())
	request := filepath.Join(t.TempDir(), "request.json")
	data, err := json.Marshal(q)
	archiveTestOK(t, err)
	archiveTestOK(t, os.WriteFile(request, data, 0600))
	child := exec.CommandContext(t.Context(), binary, "-test.run=^TestPurgeCrashMatrix$", "-test.timeout=30s")
	child.Env = append(os.Environ(), "OBERTH_PURGE_SQL_CHILD="+request)
	output, err := child.CombinedOutput()
	if q.IOError {
		if err != nil {
			t.Fatal("SQL fault harness failed", err, string(output))
		}
	} else {
		var status *exec.ExitError
		if !errors.As(err, &status) || status.ExitCode() != 91 {
			t.Fatal("child missed boundary", err, string(output))
		}
	}
	state, err := store.Open(t.Context(), q.Database, purgeStoreOptions())
	archiveTestOK(t, err)
	f.db = purgeDatabaseFixture(t, state, q.Database)
	f.logs, err = runlog.Open(t.Context(), f.directory, 4096)
	archiveTestOK(t, err)
	t.Cleanup(func() { _ = f.logs.Close() })
	f.logs.BindArchiveOwner(f.db)
}

func assertPurgeCrashRecords(t *testing.T, f purgeComposition, q purgeCrashRequest, records map[string]string) {
	t.Helper()
	if strings.HasPrefix(q.Point, "handoff.") {
		archiveTestOK(t, f.db.CommitArchive(t.Context(), "run", q.Snapshot.Proof))
		delete(records, "runs")
		after := purgeRetainedRecords(t, f.db)
		delete(after, "runs")
		if !reflect.DeepEqual(records, after) {
			t.Fatal("handoff rewrote unrelated durable records")
		}
		run, err := f.db.Run(t.Context(), "run")
		archiveTestOK(t, err)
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
	archiveTestOK(t, err)
	if len(after) < len(audits) || !reflect.DeepEqual(audits, after[:len(audits)]) {
		t.Fatal("crash rewrote audit history")
	}
	if !committed && len(after) != len(audits) {
		t.Fatal("uncommitted audit survived")
	}
}
