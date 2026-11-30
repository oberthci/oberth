package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkLogSnapshot(t *testing.T, s *Store, want ...string) {
	t.Helper()
	head := independentHead(t, s.readers)
	got, err := s.LogProtectionSnapshot(t.Context())
	requireOK(t, err)
	if len(got) != len(want) {
		t.Fatal("protection count", got, want)
	}
	for _, id := range want {
		if !got[id] {
			t.Fatal("missing protection", id, got)
		}
	}
	rows, err := s.readers.QueryContext(t.Context(), `SELECT id FROM runs`)
	requireOK(t, err)
	var ids []string
	for rows.Next() {
		var id string
		requireOK(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
	for _, id := range ids {
		reason, err := s.LogProtection(t.Context(), id)
		requireOK(t, err)
		if got[id] != (reason != archiveEligibilityUnknown) {
			t.Fatal("snapshot differs from transactional retention policy", id, got[id], reason)
		}
	}
	if got["missing"] || independentHead(t, s.readers) != head {
		t.Fatal("snapshot invented protection or changed audit")
	}
}

func TestLogSnapshotProtectionAndLineage(t *testing.T) {
	s := testStore(t)
	for _, id := range []string{"root", "child", "leaf", "other"} {
		r, _ := accepted(t, s, id)
		requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	}
	execute(t, s.writer, `UPDATE runs SET archive_handoff='sealed';
UPDATE runs SET origin=json_set(origin,'$.resumed_from','root') WHERE id='child';
UPDATE runs SET origin=json_set(origin,'$.resumed_from','child') WHERE id='leaf'`)
	checkLogSnapshot(t, s)
	for _, setup := range []string{
		`UPDATE runs SET archive_handoff='' WHERE id='leaf'`,
		`UPDATE runs SET archive_unknown=1 WHERE id='leaf'`,
	} {
		execute(t, s.writer, setup)
		checkLogSnapshot(t, s, "root", "child")
		execute(t, s.writer, `UPDATE runs SET archive_handoff='sealed',archive_unknown=0`)
	}
	execute(t, s.writer, `UPDATE runs SET origin=json_set(origin,'$.assist_requested',json('true')) WHERE id='leaf'`)
	checkLogSnapshot(t, s, "root", "child", "leaf")
	execute(t, s.writer, `UPDATE runs SET origin=json_set(origin,'$.assist_requested',json('false')) WHERE id='leaf'`)
	for _, setup := range []string{
		`INSERT INTO obligations VALUES('leaf','cancel',1,'pending','operator')`,
		`INSERT INTO publications(id,repo_id,run_id,status,value) VALUES('publication',1,'leaf','pending','{}')`,
		`INSERT INTO promotions VALUES('promotion',1,'other',1,'pending','operator','{"source_run_id":"leaf"}')`,
	} {
		execute(t, s.writer, setup)
		if strings.Contains(setup, "promotions") {
			checkLogSnapshot(t, s, "root", "child", "leaf", "other")
		} else {
			checkLogSnapshot(t, s, "root", "child", "leaf")
		}
		execute(t, s.writer, `UPDATE obligations SET value=''; UPDATE publications SET status='delivered'; UPDATE promotions SET status='passed'`)
		checkLogSnapshot(t, s)
	}
}

func TestLogSnapshotLineageBoundaries(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "root")
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	_, _ = accepted(t, s, "child")
	execute(t, s.writer, `UPDATE runs SET origin=json_set(origin,'$.resumed_from','root') WHERE id='child'`)
	checkLogSnapshot(t, s, "root", "child")
	execute(t, s.writer, `UPDATE runs SET ref='refs/heads/other',summary=json_set(summary,'$.ref','refs/heads/other') WHERE id='child'`)
	checkLogSnapshot(t, s, "child")
	execute(t, s.writer, `INSERT INTO repositories(id,upstream,name,canonical) VALUES(2,'origin','team/other','origin/team/other');
UPDATE runs SET ref='refs/heads/main',repo_id=2,summary=json_set(summary,'$.ref','refs/heads/main') WHERE id='child'`)
	checkLogSnapshot(t, s, "child")
	execute(t, s.writer, `UPDATE runs SET origin=json_set(origin,'$.resumed_from','missing') WHERE id='child'`)
	checkLogSnapshot(t, s, "child")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := s.LogProtectionSnapshot(ctx); err == nil || len(got) != 0 {
		t.Fatal("unavailable snapshot reported protection", got, err)
	}
}

func TestLogSnapshotGenerationAndPurge(t *testing.T) {
	s := testStore(t)
	parent, input := resumeAcceptance(t, s)
	child, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	generation, err := s.ReopenArchive(t.Context(), child.ID)
	requireOK(t, err)
	child, err = s.Run(t.Context(), child.ID)
	requireOK(t, err)
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: child.ID, Revision: child.Revision, Status: stepmodel.RunPassed}))
	checkLogSnapshot(t, s, parent.ID)
	f := newPurgeStateFixture(t, false)
	proof := f.snapshot.Proof
	proof.Generation = generation
	requireOK(t, s.CommitArchive(t.Context(), child.ID, proof))
	checkLogSnapshot(t, s)
	generation, err = s.ReopenArchive(t.Context(), child.ID)
	requireOK(t, err)
	checkLogSnapshot(t, s, parent.ID)
	if err := s.CommitArchive(t.Context(), child.ID, proof); err == nil {
		t.Fatal("old generation restored preview eligibility")
	}
	checkLogSnapshot(t, s, parent.ID)
	proof.Generation = generation
	requireOK(t, s.CommitArchive(t.Context(), child.ID, proof))
	checkLogSnapshot(t, s)
	f.snapshot.Proof = proof
	requireOK(t, s.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{child.ID, "receipt", f.snapshot}))
	checkLogSnapshot(t, s)
	requireOK(t, s.RecordArchiveRemoval(t.Context(), child.ID, "receipt", logcontract.ArchiveRemoval{RemainingKnown: true, DirectorySynced: true}))
	requireOK(t, s.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, child.ID, "receipt"))
	checkLogSnapshot(t, s)
	if _, err := s.ReopenArchive(t.Context(), child.ID); err == nil {
		t.Fatal("purge receipt allowed a new generation")
	}
	checkLogSnapshot(t, s)
}

func TestLogSnapshotQueryUsesIdentitySeeks(t *testing.T) {
	s := testStore(t)
	plan := queryPlan(t, s, logProtectionSnapshotSQL)
	t.Log(plan)
	if strings.Contains(plan, "run_ref") || strings.Contains(plan, "events") || !strings.Contains(plan, "SEARCH parent USING INDEX sqlite_autoindex_runs_1 (id=?)") {
		t.Fatal("protection must walk ancestor identities, without per-root lineage or event scans", plan)
	}
}

func TestLogSnapshotReaderPoolIsolation(t *testing.T) {
	s := testStore(t)
	for range 8 {
		connection, err := s.readers.Conn(t.Context())
		requireOK(t, err)
		defer func() { requireOK(t, connection.Close()) }()
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := s.LogProtectionSnapshot(ctx)
	requireOK(t, err)
}
