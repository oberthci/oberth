package store

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func frozenSchema17() schemaDefinition {
	d := currentSchema()
	d.number, d.baseline = 17, baseline17
	return d
}

// Like production: 41 consumers share an approximately 11.6 KiB ref export,
// plus a Workflow snapshot of approximately 128 KiB.
func denseAdmission(t *testing.T, view admissioncontract.PreparedView, id string) *admissioncontract.PreparedAdmission {
	t.Helper()
	view.RunID = id
	view.Workflow.Annotations = map[string]string{"fixture": strings.Repeat("w", 128<<10)}
	binding := view.SourceBindings[0]
	binding.Export.Tags = nil
	for i := 0; i < 80; i++ {
		binding.Export.Tags = append(binding.Export.Tags, sourcecontract.Ref{Name: fmt.Sprintf("refs/tags/release-%03d", i), ObjectSHA: view.ObjectSHA, CommitSHA: view.CommitSHA})
	}
	view.SourceBindings = nil
	for i := 0; i < 41; i++ {
		binding.Template = fmt.Sprintf("step-%02d", i)
		view.SourceBindings = append(view.SourceBindings, binding)
	}
	sealed, err := admissioncontract.Seal(view)
	requireOK(t, err)
	return sealed
}

func bindingAction(view admissioncontract.PreparedView) model.AuditAction {
	return model.AuditAction{Actor: "operator", Action: "ci.argo.submit.binding", ResourceType: "run", ResourceID: view.RunID,
		Details: encode(map[string]any{"reason": "admitted", "commit_sha": view.CommitSHA, "sources": view.SourceBindings})}
}

func TestPayloadWritesShareCopiesAndStaySmall(t *testing.T) {
	s := testStore(t)
	_, fixture, err := readMigrationFixture("testdata/migrations", 17)
	requireOK(t, err)
	_, input := accepted(t, s, "seed")
	for _, id := range []string{"first", "second"} {
		input.Prepared = denseAdmission(t, fixture.Run.Admission, id)
		input.Request.ReceiveID = "receive-" + id
		input.Actions = []model.AuditAction{bindingAction(input.Prepared.View())}
		_, err := acceptForTest(t.Context(), s, input)
		requireOK(t, err)
		// Replay resolves the receipt before comparing the original caller identity.
		_, err = acceptForTest(t.Context(), s, input)
		requireOK(t, err)
		got, err := s.Run(t.Context(), id)
		requireOK(t, err)
		if encode(got.Admission) != encode(input.Prepared.View()) {
			t.Fatal("writer changed public admission")
		}
	}
	view := input.Prepared.View()
	schedule := view.Clone()
	schedule.RunID, schedule.Trigger, schedule.ScheduleEntry = "", model.TriggerSchedule, "nightly"
	prepared := sealView(t, schedule)
	requireOK(t, s.RetainSchedule(t.Context(), prepared))
	repo, err := s.Repository(t.Context(), schedule.Repository, nil)
	requireOK(t, err)

	export, err := json.Marshal(view.SourceBindings[0].Export)
	requireOK(t, err)
	workflow, err := sourcecontract.CanonicalJSON(view.Workflow)
	requireOK(t, err)
	for _, body := range [][]byte{export, workflow} {
		var copies int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads WHERE digest=?`, hashBytes(body)).Scan(&copies))
		if copies != 1 {
			t.Fatalf("identical runs stored %d copies", copies)
		}
	}

	var total int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads`).Scan(&total))
	if total != 3 {
		t.Fatalf("want one seed Workflow, one shared Workflow and one shared export; got %d payloads", total)
	}
	assertPayloadColumnsSmall(t, s)
	gotSchedule, err := s.ScheduleAdmission(t.Context(), repo.ID, schedule.ScheduleEntry, prepared.View().Digest)
	requireOK(t, err)
	if encode(gotSchedule) != encode(prepared.View()) {
		t.Fatal("writer changed public schedule admission")
	}
	// Removing a schedule does not own its shared blobs; run and audit readers
	// must still resolve them, and retention keeps the same payload catalog.
	requireOK(t, s.ForgetSchedule(t.Context(), repo.ID, schedule.ScheduleEntry))
	assertRetainedPayloads(t, s, view, total)
	actions, _, err := s.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	for _, a := range actions {
		if a.Action == "ci.argo.submit.binding" && a.ResourceID == "second" && a.Details != input.Actions[0].Details {
			t.Fatal("writer changed audit details")
		}
	}
}

func assertRetainedPayloads(t *testing.T, s *Store, view admissioncontract.PreparedView, total int) {
	t.Helper()
	retainedRun, err := s.Run(t.Context(), view.RunID)
	requireOK(t, err)
	if encode(retainedRun.Admission) != encode(view) {
		t.Fatal("schedule removal damaged a shared run payload")
	}
	var retained int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads`).Scan(&retained))
	if retained != total {
		t.Fatal("schedule removal deleted retained payloads", retained, total)
	}
}

func TestPayloadMigrationGoldenAndPreMigrationRestore(t *testing.T) {
	path, fixture := migrationFixturePath(t, 17)
	old, err := open(t.Context(), path, testOptions(), frozenSchema17())
	requireOK(t, err)
	golden, err := os.ReadFile("testdata/migrations/schema17_api.golden")
	requireOK(t, err)
	before := strings.TrimSpace(string(golden))
	options := stateport.Options{WithHistory: true, Protocol: testOptions().Protocol, Schema: 17}
	var archive bytes.Buffer
	report, err := old.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	requireOK(t, old.Close())
	for range 2 {
		s, err := Open(t.Context(), path, testOptions())
		requireOK(t, err)
		assertMigrationRecords(t, s, fixture)
		if got := payloadAPIGolden(t, s, fixture); got != before {
			t.Fatal("migration changed API golden")
		}
		requireOK(t, s.Close())
	}
	backup, err := NewBackup(path)
	requireOK(t, err)
	destination := filepath.Join(t.TempDir(), "restored.sqlite")
	options.Schema = Schema
	restored, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	if restored != report {
		t.Fatal("restore changed archive report")
	}
	archived := tar.NewReader(bytes.NewReader(archive.Bytes()))
	header, err := archived.Next()
	requireOK(t, err)
	if header.Name != "oberth.sqlite" {
		t.Fatal("archive fixture has no database first")
	}
	sourceBytes, err := io.ReadAll(archived)
	requireOK(t, err)
	restoredBytes, err := os.ReadFile(destination)
	requireOK(t, err)
	if !bytes.Equal(sourceBytes, restoredBytes) {
		t.Fatal("restore rewrote archived database bytes")
	}
	// Restore keeps the source layout; only server Open migrates it.
	db := pool(destination, "ro", testOptions(), 1)
	sourceOptions := options
	sourceOptions.Schema = report.Schema
	requireOK(t, checkProtocol(t.Context(), db, sourceOptions))
	requireOK(t, checkLayout(t.Context(), db, baseline17))
	requireOK(t, db.Close())
	s, err := Open(t.Context(), destination, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	if got := payloadAPIGolden(t, s, fixture); got != before {
		t.Fatal("restore changed API golden")
	}
}

func payloadAPIGolden(t *testing.T, s *Store, fixture migrationFixture) string {
	t.Helper()
	run, err := s.Run(t.Context(), fixture.Run.ID)
	requireOK(t, err)
	received, err := s.AcceptedRuns(t.Context(), fixture.ReceiveID)
	requireOK(t, err)
	audit, head, err := s.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	admin, err := s.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 100})
	requireOK(t, err)
	return encode([]any{run, received, audit, head, admin})
}

func seedDenseLegacy(t *testing.T, path string, count int) {
	t.Helper()
	_, fixture, err := readMigrationFixture("testdata/migrations", 17)
	requireOK(t, err)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	var receipt receiveBinding
	requireOK(t, json.Unmarshal(fixture.ReceiveBinding, &receipt))
	var head stateport.AuditHead
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT id,hash FROM audit_head`).Scan(&head.ID, &head.SHA256))
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("dense-%03d", i)
		view := fixture.Run.Admission.Clone()
		view.Workflow.Name = id
		sealed := denseAdmission(t, view, id)
		admission, err := json.Marshal(sealed)
		requireOK(t, err)
		_, err = tx.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
SELECT ?,repo_id,ref,status,release,origin,json_set(summary,'$.id',?),?,step_count,steps_planned_exact,steps_pending FROM runs WHERE id=?`, id, id, admission, fixture.Run.ID)
		requireOK(t, err)
		action := bindingAction(sealed.View())
		receipt.Runs[0].RunID = id
		receipt.Runs[0].Actions = []model.AuditAction{action}
		_, err = tx.ExecContext(t.Context(), `INSERT INTO receives VALUES(?,?,?)`, "receive-"+id, fixture.Repository.ID, encode(receipt))
		requireOK(t, err)
		action.ID, action.CreatedAt = head.ID+1, fixture.Audit[0].CreatedAt
		hash := stateport.AuditDigest(testOptions().Protocol.AuditDomain, head.SHA256, action)
		_, err = tx.ExecContext(t.Context(), `INSERT INTO audit VALUES(?,?,?,?,?,?,?,?,?)`, action.ID, action.Actor, action.Action, action.ResourceType, action.ResourceID, action.Details, action.CreatedAt.Format(timestampFormat), head.SHA256, hash)
		requireOK(t, err)
		head = stateport.AuditHead{ID: action.ID, SHA256: hash}
	}
	_, err = tx.ExecContext(t.Context(), `UPDATE audit_head SET id=?,hash=?`, head.ID, head.SHA256)
	requireOK(t, err)
	requireOK(t, tx.Commit())
}

func TestPayloadMigrationManyRunsSizeAndResume(t *testing.T) {
	t.Parallel()
	path, _ := migrationFixturePath(t, 17)
	seedDenseLegacy(t, path, 48)
	before, err := os.Stat(path)
	requireOK(t, err)
	db := pool(path, "rw", testOptions(), 1)
	// Simulate process exit after a committed installation and first data batch.
	_, err = db.ExecContext(t.Context(), payloadSchema)
	requireOK(t, err)
	after, err := payloadBatch(t.Context(), db, payloadColumn{"runs", "admission", "admission"}, 0)
	requireOK(t, err)
	if after == 0 {
		t.Fatal("empty migration batch")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = payloadBatch(ctx, db, payloadColumn{"runs", "admission", "admission"}, after)
	if err == nil {
		t.Fatal("cancelled batch committed")
	}
	// Exercise restart with a mixture of inline and referenced audit rows too.
	_, err = payloadBatch(t.Context(), db, payloadColumn{"audit", "details", "audit"}, 0)
	requireOK(t, err)
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	actions, _, err := s.Audit(t.Context(), 0, 200)
	requireOK(t, err)
	if len(actions) < 48 {
		t.Fatal("migration lost audit rows")
	}
	r, err := s.Run(t.Context(), "dense-047")
	requireOK(t, err)
	if len(r.Admission.SourceBindings) != 41 || len(r.Admission.SourceBindings[0].Export.Tags) != 80 {
		t.Fatal("migration lost exports")
	}
	requireOK(t, s.Close())
	compact, err := os.Stat(path)
	requireOK(t, err)
	ratio := float64(compact.Size()) / float64(before.Size())
	t.Logf("48 dense runs: %d -> %d bytes; %.2fx smaller (%.2f%% retained)", before.Size(), compact.Size(), 1/ratio, ratio*100)
	// 41 export copies in three columns become one shared export. The remaining
	// binding metadata and indexes should be well below 15% of the old database.
	if ratio > 0.15 {
		t.Fatalf("dedup size regression: retained %.1f%%, expected <=15%%", ratio*100)
	}
}

func TestPayloadResolverRejectsMissingOrChangedContent(t *testing.T) {
	s := testStore(t)
	_, fixture, err := readMigrationFixture("testdata/migrations", 17)
	requireOK(t, err)
	_, input := accepted(t, s, "seed")
	input.Prepared = denseAdmission(t, fixture.Run.Admission, "resolve")
	input.Request.ReceiveID = "receive-resolve"
	_, err = acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	body, err := json.Marshal(input.Prepared.View().SourceBindings[0].Export)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `DROP TRIGGER payload_immutable; UPDATE payloads SET value='{}' WHERE digest=?`, hashBytes(body))
	requireOK(t, err)
	if _, err = s.Run(t.Context(), "resolve"); err == nil {
		t.Fatal("corrupt content resolved")
	}
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = resolvePayloadJSON(t.Context(), tx, []byte(`{"workflow":{"$payload":"missing"}}`), "admission")
	if err == nil {
		t.Fatal("missing content resolved")
	}
}

func assertPayloadColumnsSmall(t *testing.T, s *Store) {
	t.Helper()
	// Check every hot column independently; any inline-write regression fails even
	// if the other writers still deduplicate correctly.
	for _, query := range []string{
		`SELECT max(length(admission)) FROM runs`,
		`SELECT max(length(binding)) FROM receives`,
		`SELECT max(length(details)) FROM audit`,
		`SELECT max(length(value)) FROM schedule_admissions`,
	} {
		var size int
		requireOK(t, s.readers.QueryRowContext(t.Context(), query).Scan(&size))
		if size > 64<<10 {
			t.Fatalf("inline payload returned: %s = %d bytes (limit 65536)", query, size)
		}
	}
}
