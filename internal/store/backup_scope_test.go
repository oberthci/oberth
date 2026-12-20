package store

import (
	"archive/tar"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func essentialFixture(t *testing.T) *Store {
	t.Helper()
	path, _ := migrationFixturePath(t, 22)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	for _, statement := range []string{
		`INSERT INTO run_issue_mentions VALUES('migration-run','[90]',0)`,
		`INSERT INTO keys VALUES('backup-key','backup-account',1,'[]','operator',0,0,NULL,NULL)`,
		`INSERT INTO credentials VALUES('backup-credential','backup-key','2027-01-01T00:00:00Z',0,NULL)`,
		`INSERT INTO pins VALUES('backup-pin','backup-key')`,
		`INSERT INTO install_admin VALUES(1,'backup-key','backup-pin')`,
		`INSERT INTO invitations VALUES('backup-invite','backup-invite-digest','{}',0,'','')`,
		`INSERT INTO secret_grants(repo_id,file,step,path,audience,revoked) VALUES(1,'pipeline','build','secret','audience',0)`,
		`INSERT INTO capabilities VALUES(1,'{}',0)`,
		`INSERT INTO schedule_pauses VALUES(1,'daily',1)`,
		`INSERT INTO schedule_admissions VALUES(2,1,'daily','backup-schedule',X'7b7d')`,
		`INSERT INTO pvc_owners VALUES('backup-volume',1,'default')`,
	} {
		execute(t, s.writer, statement)
	}
	run, err := s.Run(t.Context(), "migration-run")
	requireOK(t, err)
	view := run.Admission
	view.RunID = ""
	view.Trigger = model.TriggerSchedule
	view.ScheduleEntry = "payload-schedule"
	prepared, err := admissioncontract.Seal(view)
	requireOK(t, err)
	requireOK(t, s.RetainSchedule(t.Context(), prepared))
	blob := bytes.Repeat([]byte("history-only"), 4096)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO payloads VALUES(?,?)`, hashBytes(blob), blob)
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueLockRequest{ID: 90, Owner: "operator"}))
	group, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueMilestone, Title: "Backup grouping", Upstream: "origin"})
	requireOK(t, err)
	_, err = s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: 90, Milestones: []int64{group.ID}})
	requireOK(t, err)
	execute(t, s.writer, `UPDATE sqlite_sequence SET seq=200 WHERE name='issues'`)
	return s
}

// This independent oracle deliberately names essentials without consulting the
// production scope. Dropping issues from that scope must fail this round trip.
func TestEssentialBackupRoundTrip(t *testing.T) {
	s := essentialFixture(t)
	for _, history := range []bool{false, true} {
		t.Run(map[bool]string{false: "essential", true: "history"}[history], func(t *testing.T) {
			restored, _ := scopeRoundTrip(t, s, history)
			assertEssentialTables(t, s, restored)
			if history {
				for name := range backupTables(Schema) {
					if !reflect.DeepEqual(backupRows(t, s.readers, name), backupRows(t, restored.readers, name)) {
						t.Errorf("history table %s changed", name)
					}
				}
				return
			}
			assertEmptyHistory(t, restored)
			assertSchedulePayloads(t, s, restored)
			assertRestoreSeam(t, s, restored)
			run, _ := accepted(t, restored, "after-essential-restore")
			if run.ID != "after-essential-restore" {
				t.Fatal("restored store refused a run")
			}
			verifyBackupAudit(t, restored, false)
		})
	}
}

func scopeRoundTrip(t *testing.T, s *Store, history bool) (*Store, []byte) {
	t.Helper()
	options := backupOptions(s)
	options.WithHistory = history
	var archive bytes.Buffer
	report, err := s.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	t.Logf("scope=%s archive_bytes=%d", report.BackupScope(), archive.Len())
	if report.BackupScope() != options.BackupScope() {
		t.Fatal("wrong scope", report)
	}
	b := backupForTest(t, s)
	inspected, err := b.Inspect(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	if inspected != report {
		t.Fatal("inspection changed scope", report, inspected)
	}
	path := filepath.Join(t.TempDir(), "restored.sqlite")
	restoredReport, err := b.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: path}, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	if restoredReport != report {
		t.Fatal("restore changed archive report")
	}
	restored, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, restored.Close()) })
	return restored, archive.Bytes()
}

func assertEssentialTables(t *testing.T, source, restored *Store) {
	t.Helper()
	essentials := strings.Fields("protocol upstreams repositories issues issue_milestones issue_leases keys credentials pins install_admin invitations secret_grants capabilities authority_revision authority_grants schedule_pauses schedule_admissions pvc_owners")
	for _, name := range essentials {
		before := backupRows(t, source.readers, name)
		if len(before) == 0 {
			t.Fatalf("empty essential fixture table %s", name)
		}
		if got := backupRows(t, restored.readers, name); !reflect.DeepEqual(got, before) {
			t.Errorf("essential table %s changed", name)
		}
	}
	var seq int
	requireOK(t, restored.readers.QueryRowContext(t.Context(), `SELECT seq FROM sqlite_sequence WHERE name='issues'`).Scan(&seq))
	if seq != 200 {
		t.Fatal("issue identity counter changed", seq)
	}
}

func assertEmptyHistory(t *testing.T, s *Store) {
	t.Helper()
	for name, keep := range backupTables(Schema) {
		if keep || name == "audit" {
			continue
		}
		if len(backupRows(t, s.readers, name)) != 0 {
			t.Errorf("history table %s survived", name)
		}
	}
}

func assertRestoreSeam(t *testing.T, source, restored *Store) {
	t.Helper()
	actions, head, err := restored.Audit(t.Context(), 0, 200)
	requireOK(t, err)
	if len(actions) != 1 || head.ID != 1 || actions[0].Action != restoreSeamAction {
		t.Fatal("restore did not write exactly one seam", actions, head)
	}
	var seam auditSeam
	requireOK(t, json.Unmarshal([]byte(actions[0].Details), &seam))
	if seam.End.Head != independentHead(t, source.readers) || seam.End.Time == "" {
		t.Fatal("seam lost source endpoint", seam)
	}
	_, err = restored.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 200})
	requireOK(t, err)
}

func backupRows(t *testing.T, db *sql.DB, name string) []string {
	t.Helper()
	return backupSelectedRows(t, db, name, "*")
}

func backupSelectedRows(t *testing.T, db *sql.DB, name, selection string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT `+selection+` FROM "`+name+`"`)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	columns, err := rows.Columns()
	requireOK(t, err)
	values := make([]any, len(columns))
	targets := make([]any, len(columns))
	for i := range values {
		targets[i] = &values[i]
	}
	out := []string{}
	for rows.Next() {
		requireOK(t, rows.Scan(targets...))
		body, err := json.Marshal(values)
		requireOK(t, err)
		out = append(out, string(body))
	}
	requireOK(t, rows.Err())
	slices.Sort(out)
	return out
}

func verifyBackupAudit(t *testing.T, s *Store, refused bool) {
	t.Helper()
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	_, err = verifyAudit(t.Context(), tx, s.options.Protocol.AuditDomain)
	if refused {
		requireCode(t, err, publicerr.SchemaRefused)
	} else {
		requireOK(t, err)
	}
}

func TestEssentialAuditSeamRefusesUnrecordedAndSecond(t *testing.T) {
	for _, damage := range []string{"unrecorded", "second", "gap", "bad-record"} {
		t.Run(damage, func(t *testing.T) {
			s := essentialFixture(t)
			options := backupOptions(s)
			options.WithHistory = false
			var archive bytes.Buffer
			_, err := s.Snapshot(t.Context(), options, &archive)
			requireOK(t, err)
			path := filepath.Join(t.TempDir(), "restored.sqlite")
			_, err = backupForTest(t, s).Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: path}, &archive)
			requireOK(t, err)
			restored, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			defer func() { requireOK(t, restored.Close()) }()
			actions, _, err := restored.Audit(t.Context(), 0, 200)
			requireOK(t, err)
			action := actions[0]
			var previous string
			requireOK(t, restored.readers.QueryRowContext(t.Context(), `SELECT previous FROM audit WHERE id=1`).Scan(&previous))
			execute(t, restored.writer, `DROP TRIGGER audit_immutable`)
			switch damage {
			case "unrecorded":
				action.Action = "other.action"
			case "bad-record":
				action.Details = `{}`
			case "gap":
				action.ID = 2
			case "second":
				action.ID = 2
				var seam auditSeam
				requireOK(t, json.Unmarshal([]byte(action.Details), &seam))
				seam.End = auditEnd{Head: independentHead(t, restored.readers), Time: action.CreatedAt.Format(timestampFormat)}
				body, err := json.Marshal(seam)
				requireOK(t, err)
				action.Details = string(body)
				previous = seam.End.Head.SHA256
			}
			hash := stateport.AuditDigest(restored.options.Protocol.AuditDomain, previous, action)
			if damage == "second" {
				_, err = restored.writer.ExecContext(t.Context(), `INSERT INTO audit VALUES(?,?,?,?,?,?,?,?,?)`, action.ID, action.Actor, action.Action, action.ResourceType, action.ResourceID, action.Details, action.CreatedAt.Format(timestampFormat), previous, hash)
			} else {
				_, err = restored.writer.ExecContext(t.Context(), `UPDATE audit SET id=?,action=?,details=?,previous=?,hash=? WHERE id=1`, action.ID, action.Action, action.Details, previous, hash)
			}
			requireOK(t, err)
			_, err = restored.writer.ExecContext(t.Context(), `UPDATE audit_head SET id=?,hash=?`, action.ID, hash)
			requireOK(t, err)
			verifyBackupAudit(t, restored, true)
			_, _, err = restored.Audit(t.Context(), 0, 200)
			requireCode(t, err, publicerr.SchemaRefused)
			_, err = restored.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 200})
			requireCode(t, err, publicerr.SchemaRefused)
		})
	}
}

func TestEssentialBackupBoundExcludesHistory(t *testing.T) {
	s := essentialFixture(t)
	// An unreferenced blob is history too and must not consume essential space.
	blob := bytes.Repeat([]byte("x"), 2<<20)
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO payloads VALUES(?,?)`, hashBytes(blob), blob)
	requireOK(t, err)
	options := backupOptions(s)
	options.MaxBytes = 1 << 20
	_, err = s.Snapshot(t.Context(), options, &bytes.Buffer{})
	requireCode(t, err, publicerr.DatabaseTooLarge)
	options.WithHistory = false
	_, err = s.Snapshot(t.Context(), options, &bytes.Buffer{})
	requireOK(t, err)
}

func TestEssentialBackupPinsCommittedState(t *testing.T) {
	s := essentialFixture(t)
	before := backupRows(t, s.readers, "issues")
	head := independentHead(t, s.readers)
	b := backupForTest(t, s)
	changed := false
	b.Progress = func() {
		if changed {
			return
		}
		changed = true
		_, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "later issue"})
		requireOK(t, err)
	}
	options := backupOptions(s)
	options.WithHistory = false
	var archive bytes.Buffer
	report, err := b.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	if !changed || !report.Essential {
		t.Fatal("source snapshot was not pinned", report)
	}
	path := filepath.Join(t.TempDir(), "restored.sqlite")
	_, err = b.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: path}, &archive)
	requireOK(t, err)
	db := pool(path, "ro", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	var details string
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT details FROM audit WHERE id=1`).Scan(&details))
	var seam auditSeam
	requireOK(t, json.Unmarshal([]byte(details), &seam))
	if seam.End.Head != head {
		t.Fatal("source audit snapshot was not pinned", seam)
	}
	if got := backupRows(t, db, "issues"); !reflect.DeepEqual(got, before) {
		t.Fatal("essential backup mixed committed revisions")
	}
}

func TestBackupScopeClassifiesEveryTable(t *testing.T) {
	s := testStore(t)
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	names, err := backupTableNames(t.Context(), tx)
	requireOK(t, err)
	tables := backupTables(Schema)
	if len(names) != len(tables) {
		t.Fatal("backup scope has missing or obsolete tables", names, tables)
	}
	for _, name := range names {
		if _, ok := tables[name]; !ok {
			t.Errorf("table %s has no backup scope", name)
		}
	}
}

func TestEssentialArchiveLabelCannotHideHistory(t *testing.T) {
	s := essentialFixture(t)
	path := filepath.Join(t.TempDir(), "history.sqlite")
	requireOK(t, snapshotDatabase(t.Context(), s.path, path, stateport.DefaultMaxBytes))
	report, err := verifyDatabase(t.Context(), path, backupOptions(s))
	requireOK(t, err)
	report.Essential = true
	var archive bytes.Buffer
	requireOK(t, emitArchive(t.Context(), archiveOutput{path: path, options: backupOptions(s), report: report, out: &archive}))
	_, err = backupForTest(t, s).Inspect(t.Context(), backupOptions(s), &archive)
	requireCode(t, err, publicerr.SchemaRefused)
}

func assertSchedulePayloads(t *testing.T, source, restored *Store) {
	t.Helper()
	var digest string
	requireOK(t, source.readers.QueryRowContext(t.Context(), `SELECT digest FROM schedule_admissions WHERE entry='payload-schedule'`).Scan(&digest))
	want, err := source.ScheduleAdmission(t.Context(), 1, "payload-schedule", digest)
	requireOK(t, err)
	got, err := restored.ScheduleAdmission(t.Context(), 1, "payload-schedule", digest)
	requireOK(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("essential schedule payload changed")
	}
	if len(backupRows(t, restored.readers, "payloads")) == 0 || len(backupRows(t, restored.readers, "payloads")) >= len(backupRows(t, source.readers, "payloads")) {
		t.Fatal("essential payload owners were not filtered")
	}
	var missing int
	requireOK(t, restored.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads
 LEFT JOIN payload_list_refs USING(digest) WHERE payload_list_refs.digest IS NULL`).Scan(&missing))
	if missing != 0 {
		t.Fatalf("%d restored payloads lack their list projections", missing)
	}
}

func TestEssentialBackupPreservesAllCounters(t *testing.T) {
	s := essentialFixture(t)
	requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{atomicEvent(s, "old-identity")}))
	execute(t, s.writer, `UPDATE sqlite_sequence SET seq=seq+1000`)
	before := backupRows(t, s.readers, "sqlite_sequence")
	restored, _ := scopeRoundTrip(t, s, false)
	if got := backupRows(t, restored.readers, "sqlite_sequence"); !reflect.DeepEqual(got, before) {
		t.Fatal("identity counters changed", before, got)
	}
	var oldRun, oldEvent int64
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT seq FROM sqlite_sequence WHERE name='runs'`).Scan(&oldRun))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT seq FROM sqlite_sequence WHERE name='events'`).Scan(&oldEvent))
	run, _ := accepted(t, restored, "new-identity")
	requireOK(t, restored.RecordEvents(t.Context(), []stateport.EventWrite{atomicEvent(restored, "new-identity")}))
	page, err := restored.Events(t.Context(), stateport.EventFilter{Repositories: []string{"origin/team/repo"}, After: oldEvent, Limit: 10})
	requireOK(t, err)
	if run.Sequence <= oldRun || len(page.Events) != 1 || page.Events[0].ID <= oldEvent {
		t.Fatal("identities restarted below old cursors", oldRun, run.Sequence, oldEvent, page)
	}
}

func TestBackupCopiesCountersLast(t *testing.T) {
	s := testStore(t)
	execute(t, s.writer, `CREATE TABLE z_identity(id INTEGER PRIMARY KEY AUTOINCREMENT)`)
	execute(t, s.writer, `INSERT INTO z_identity VALUES(500)`)
	execute(t, s.writer, `DELETE FROM z_identity`)
	execute(t, s.writer, `INSERT INTO z_identity VALUES(1)`)
	source, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { requireOK(t, source.Rollback()) }()
	names, err := backupTableNames(t.Context(), source)
	requireOK(t, err)
	if names[len(names)-1] != "sqlite_sequence" {
		t.Fatal("counters must be copied after every table", names)
	}
	target, err := createBackupTarget(filepath.Join(t.TempDir(), "counters.sqlite"))
	requireOK(t, err)
	defer func() { requireOK(t, target.Close()) }()
	tx, err := target.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	_, err = tx.ExecContext(t.Context(), `CREATE TABLE z_identity(id INTEGER PRIMARY KEY AUTOINCREMENT)`)
	requireOK(t, err)
	copier := tableBackup{source: source, target: tx}
	for _, name := range names {
		if name == "sqlite_sequence" || name == "z_identity" {
			requireOK(t, copier.copy(t.Context(), name))
		}
	}
	var seq int64
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT seq FROM sqlite_sequence WHERE name='z_identity'`).Scan(&seq))
	if seq != 500 {
		t.Fatal("later table overwrote its counter", seq)
	}
}

func TestEssentialArchiveCannotBeRelabelledFull(t *testing.T) {
	s := essentialFixture(t)
	options := backupOptions(s)
	options.WithHistory = false
	var archive bytes.Buffer
	_, err := s.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	for _, omit := range []bool{false, true} {
		changed := alteredArchive(t, archive.Bytes(), func(h *tar.Header, body []byte) []byte {
			if h.Name != "manifest.json" {
				return body
			}
			var fields map[string]any
			requireOK(t, json.Unmarshal(body, &fields))
			fields["essential"] = false
			if omit {
				delete(fields, "essential")
			}
			body, err := json.Marshal(fields)
			requireOK(t, err)
			return body
		})
		b := backupForTest(t, s)
		_, err := b.Inspect(t.Context(), options, bytes.NewReader(changed))
		requireCode(t, err, publicerr.SchemaRefused)
		destination := filepath.Join(t.TempDir(), "relabeled.sqlite")
		_, err = b.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(changed))
		requireCode(t, err, publicerr.SchemaRefused)
		if _, err := os.Stat(destination); !os.IsNotExist(err) {
			t.Fatal("relabeled archive was published", err)
		}
	}
}

func TestEssentialSnapshotCarriesSeamBeforeRestore(t *testing.T) {
	s := essentialFixture(t)
	restored, archive := scopeRoundTrip(t, s, false)
	reader := tar.NewReader(bytes.NewReader(archive))
	var database []byte
	for {
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		requireOK(t, err)
		if h.Name == "oberth.sqlite" {
			database, err = io.ReadAll(reader)
			requireOK(t, err)
		}
	}
	if len(database) == 0 {
		t.Fatal("missing database member")
	}
	path := filepath.Join(t.TempDir(), "snapshot.sqlite")
	requireOK(t, os.WriteFile(path, database, 0600))
	db := pool(path, "ro", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	for _, name := range []string{"audit", "audit_head"} {
		if got, want := backupRows(t, db, name), backupRows(t, restored.readers, name); len(got) != 1 || !reflect.DeepEqual(got, want) {
			t.Fatal("restore changed the snapshot seam", name, got, want)
		}
	}
	// Full export after new activity retains the seam and the following chain.
	accepted(t, restored, "after-seam")
	full, _ := scopeRoundTrip(t, restored, true)
	if !reflect.DeepEqual(backupRows(t, full.readers, "audit"), backupRows(t, restored.readers, "audit")) {
		t.Fatal("history rebackup changed audit")
	}
	essential, _ := scopeRoundTrip(t, restored, false)
	assertRestoreSeam(t, restored, essential)
}
