package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func logPreviewScaleFixture(t *testing.T) serverAdministration {
	t.Helper()
	db := newPurgeDatabase(t)
	r, _ := purgeAccepted(t, db, "archive-seed", false)
	archiveTestOK(t, db.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, purgeRunBinding(r)))
	generation, err := db.ReopenArchive(t.Context(), r.ID)
	archiveTestOK(t, err)
	r, err = db.Run(t.Context(), r.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, db.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	proof := logcontract.ArchiveProof{Version: logcontract.ArchiveVersion, Generation: generation, WorkflowUID: "uid", Digest: fmt.Sprintf("%064x", 1), Body: logcontract.ArchiveFile{Present: true, Device: 1, Inode: 2, Logical: 14, Allocated: 4096}, Index: logcontract.ArchiveFile{Present: true, Device: 1, Inode: 3, Logical: 2, Allocated: 4096}}
	archiveTestOK(t, db.CommitArchive(t.Context(), r.ID, proof))
	_, err = db.sql.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<9999)
INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending,archive_generation,archive_handoff)
SELECT printf('archive-%05d',i),repo_id,ref,status,release,
json_set(origin,'$.workflow_uid',printf('uid-%05d',i)),json_set(summary,'$.id',printf('archive-%05d',i)),admission,
step_count,steps_planned_exact,steps_pending,archive_generation,json_set(archive_handoff,'$.workflow_uid',printf('uid-%05d',i))
FROM runs,n WHERE id='archive-seed';
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000)
INSERT INTO events(repo,kind,dedupe,at,value)
SELECT 'origin/team/repo','run.updated',printf('scale-%d',i),'2026-11-16T12:00:00Z',json_object('run_id',printf('archive-%05d',i%9999+1)) FROM n`)
	archiveTestOK(t, err)
	_, _ = purgeAccepted(t, db, "preview-writer", false)
	c := testComposition(t)
	c.config.DatabaseFile, c.store = db.path, db.Store
	dir := filepath.Join(t.TempDir(), "logs")
	c.logs, err = runlog.Open(t.Context(), dir, 4096)
	archiveTestOK(t, err)
	t.Cleanup(func() { archiveTestOK(t, c.logs.Close()) })
	for i := range 10000 {
		id := fmt.Sprintf("archive-%05d", i)
		if i == 0 {
			id = "archive-seed"
		}
		archiveTestOK(t, os.WriteFile(filepath.Join(dir, id+".log"), []byte("retained logs\n"), 0600))
		archiveTestOK(t, os.WriteFile(filepath.Join(dir, id+".index.json"), []byte("{}"), 0600))
	}
	return serverAdministration{&serverOwners{c: c}}
}

func TestLogPreviewScale(t *testing.T) {
	a := logPreviewScaleFixture(t)
	t.Run("Idle", func(t *testing.T) { checkLogPreviewScale(t, a) })
	t.Run("UnderWriters", func(t *testing.T) {
		writes := startLogPreviewWriters(t, a)
		checkLogPreviewScale(t, a)
		if writes.Load() == 0 {
			t.Fatal("preview did not overlap writer transactions")
		}
	})
	t.Run("ReaderIsolation", func(t *testing.T) { checkLogPreviewReaderIsolation(t, a) })
}

func startLogPreviewWriters(t *testing.T, a serverAdministration) *atomic.Int64 {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var writers sync.WaitGroup
	var writes atomic.Int64
	for range 30 {
		writers.Go(func() {
			for ctx.Err() == nil {
				if _, err := a.owner.c.store.ReopenArchive(ctx, "preview-writer"); err != nil {
					if ctx.Err() == nil {
						t.Error(err)
					}
					return
				}
				writes.Add(1)
			}
		})
	}
	t.Cleanup(func() { cancel(); writers.Wait() })
	return &writes
}

func checkLogPreviewScale(t *testing.T, a serverAdministration) {
	t.Helper()
	for i := range 5 {
		read, stop := context.WithTimeout(t.Context(), 10*time.Second)
		start := time.Now() //nolint:forbidigo // Measure the real database and filesystem read deadline.
		status, err := a.Status(read, "admin_version")
		elapsed := time.Since(start) //nolint:forbidigo // Measure the real database and filesystem read deadline.
		stop()
		t.Logf("preview %d: %s, err=%v", i+1, elapsed, err)
		if err != nil || elapsed > 5*time.Second {
			t.Errorf("preview exceeded its five-second margin within the ten-second read deadline: %s, %v", elapsed, err)
			continue
		}
		p := status.LogStorage
		if p == nil || !p.Complete || p.Atomic || p.Body.Logical != 140000 || p.Index.Logical != 20000 || p.Unclassified.Logical != 160000 || p.Protected.Logical != 0 || p.ReclaimableBytes != nil {
			t.Fatal("preview lost exact physical accounting or advisory bounds", p)
		}
	}
}

func checkLogPreviewReaderIsolation(t *testing.T, a serverAdministration) {
	t.Helper()
	const previews = 3 // Contend for the two admin readers within the real request deadline.
	startLogPreviewWriters(t, a)
	start := make(chan struct{})
	results := make(chan error, previews)
	for range previews {
		go func() {
			<-start
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, err := a.Status(ctx, "admin_version")
			results <- err
		}()
	}
	close(start)
	var longest time.Duration
	for range 100 {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		started := time.Now() //nolint:forbidigo // Bound contention in the real reader pool.
		_, _, err := a.owner.c.store.StateMetadata(ctx)
		longest = max(longest, time.Since(started)) //nolint:forbidigo // Bound contention in the real reader pool.
		cancel()
		if err != nil {
			t.Error("installation previews starved an unrelated reader", err)
			break
		}
	}
	for range previews {
		archiveTestOK(t, <-results)
	}
	t.Logf("100 unrelated reads during three previews and 30 writers: maximum %s", longest)
}
