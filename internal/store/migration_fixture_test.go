package store

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

type migrationFixture struct {
	Assistance        model.AssistHistory `json:"assistance,omitempty"`
	CycleRows         []json.RawMessage   `json:"cycle_rows,omitempty"`
	SourceTree        string              `json:"source_tree"`
	BuilderSHA256     string              `json:"builder_sha256"`
	Schema            int                 `json:"schema"`
	SHA256            string              `json:"sha256"`
	Run               stateport.Run
	Repository        stateport.Repository
	Issues            []model.Issue
	Grants            stateport.AuthoritySnapshot
	Audit             []model.AuditAction
	Observations      []stateport.ObservationRecord `json:"observations,omitempty"`
	ReceiveID         string                        `json:"receive_id,omitempty"`
	ReceiveBinding    json.RawMessage               `json:"receive_binding,omitempty"`
	Purge             *stateport.PurgeReceipt       `json:"purge,omitempty"`
	ArchiveGeneration int64                         `json:"archive_generation,omitempty"`
	ArchiveUnknown    bool                          `json:"archive_unknown,omitempty"`
}

func readMigrationFixture(directory string, number int) ([]byte, migrationFixture, error) {
	body, fixture, err := readFixture(directory, fmt.Sprintf("schema%d", number))
	if err == nil {
		err = fixture.validate(number, body)
	}
	return body, fixture, err
}

func readFixture(directory, stem string) ([]byte, migrationFixture, error) {
	var fixture migrationFixture
	name := filepath.Join(directory, stem)
	metadata, err := os.ReadFile(name + ".json")
	if err != nil {
		return nil, fixture, err
	}
	fixture, err = decodeMigrationFixture(metadata)
	if err != nil {
		return nil, fixture, err
	}
	if err := fixture.projectAssistStepCounts(); err != nil {
		return nil, fixture, err
	}
	fixture.Run.Assistance = fixture.Assistance.Clone()
	builder, err := os.ReadFile(name + "_build_test.go.txt")
	if err != nil {
		return nil, fixture, err
	}
	if fixture.BuilderSHA256 != fmt.Sprintf("%x", sha256.Sum256(builder)) {
		return nil, fixture, fmt.Errorf("fixture %s builder digest differs", stem)
	}
	file, err := os.Open(name + ".sqlite.gz")
	if err != nil {
		return nil, fixture, err
	}
	defer func() { _ = file.Close() }()
	zipped, err := gzip.NewReader(file)
	if err != nil {
		return nil, fixture, err
	}
	defer func() { _ = zipped.Close() }()
	body, err := io.ReadAll(io.LimitReader(zipped, 32<<20))
	if err != nil {
		return nil, fixture, err
	}
	if err := fixture.validateDigest(body); err != nil {
		return nil, fixture, err
	}
	return body, fixture, nil
}

func (f migrationFixture) validateDigest(body []byte) error {
	if f.Schema < 22 || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(f.SourceTree) || f.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) {
		return fmt.Errorf("schema %d fixture provenance differs", f.Schema)
	}
	return nil
}

func (f migrationFixture) validate(number int, body []byte) error {
	if err := f.validateDigest(body); err != nil {
		return err
	}
	if f.Schema != number {
		return fmt.Errorf("schema %d fixture has schema %d", number, f.Schema)
	}
	if len(f.Issues) < 2 || f.Run.ID == "" || f.Repository.ID == 0 || len(f.Grants.Grants) == 0 || len(f.Audit) == 0 {
		return fmt.Errorf("schema %d fixture has no preservation oracle", number)
	}
	if !f.hasAssistEvidence() {
		return fmt.Errorf("schema %d fixture lacks cycle or retained history evidence", number)
	}
	return nil
}

func (f migrationFixture) hasAssistEvidence() bool {
	return len(f.CycleRows) >= 2 && f.Assistance.Count >= 2 && f.hasObservationEvidence()
}

func (f migrationFixture) hasObservationEvidence() bool {
	return len(f.Observations) > 0 && f.ReceiveID != "" && json.Valid(f.ReceiveBinding) && f.Purge != nil
}

func migrationFixturePath(t *testing.T, number int) (string, migrationFixture) {
	t.Helper()
	body, fixture, err := readMigrationFixture("testdata/migrations", number)
	requireOK(t, err)
	path := filepath.Join(t.TempDir(), "state.sqlite")
	requireOK(t, os.WriteFile(path, body, 0600))
	return path, fixture
}

func assertMigrationRecords(t *testing.T, s *Store, want migrationFixture) {
	t.Helper()
	var number int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&number))
	want.Issues = migrationIssueStates(number, want.Issues)
	runRead, auditRead := s.Run, s.Audit
	if number < 33 {
		// Read old data through the current projector on a disposable copy.
		// The database under rollback/layout test remains at its exact schema.
		runRead = legacyMigrationRunReader(t, s).Run
	}
	run, err := runRead(t.Context(), want.Run.ID)
	requireOK(t, err)
	repository, err := s.Repository(t.Context(), want.Repository.Canonical, nil)
	requireOK(t, err)
	issues, err := migrationIssues(t.Context(), s)
	requireOK(t, err)
	grants, err := s.Grants(t.Context(), nil)
	requireOK(t, err)
	audit, _, err := auditRead(t.Context(), 0, 100)
	requireOK(t, err)
	got := want
	got.Run, got.Repository, got.Issues, got.Grants, got.Audit = run, repository, issues, grants, audit
	if want.Schema >= 9 {
		got.CycleRows = migrationCycleRows(t, s)
	}
	if want.Schema >= 8 {
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT archive_generation,archive_unknown FROM runs WHERE id=?`, want.Run.ID).Scan(&got.ArchiveGeneration, &got.ArchiveUnknown))
	}
	got.Observations = migrationObservations(t, s, want.Observations)
	if want.Purge != nil {
		purge, err := s.PurgeReceipt(t.Context(), want.Purge.RunID)
		requireOK(t, err)
		got.Purge = &purge
	}
	if want.ReceiveID != "" {
		if err := s.readers.QueryRowContext(t.Context(), `SELECT binding FROM receives WHERE id=?`, want.ReceiveID).Scan(&got.ReceiveBinding); err != nil {
			t.Fatal("migration lost receive receipt", err)
		}
		tx, err := s.readers.BeginTx(t.Context(), nil)
		requireOK(t, err)
		resolve := resolvePayloadJSON
		got.ReceiveBinding, err = resolve(t.Context(), tx, got.ReceiveBinding, "receive")
		requireOK(t, err)
		requireOK(t, tx.Rollback())
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("migration changed retained records or observations", encode(got), encode(want))
	}
	_, err = runRead(t.Context(), "missing-migration-run")
	requireCode(t, err, publicerr.NotFound)
	_, err = s.Repository(t.Context(), "origin/team/missing", nil)
	requireCode(t, err, publicerr.NotFound)
	if number >= 28 {
		_, err = s.ScopedIssue(t.Context(), stateport.IssueScope{}, 123456)
	} else {
		var raw string
		err = databaseError(s.readers.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=?`, 123456).Scan(&raw))
	}
	requireCode(t, err, publicerr.NotFound)
}

func migrationObservations(t *testing.T, s *Store, want []stateport.ObservationRecord) []stateport.ObservationRecord {
	t.Helper()
	var out []stateport.ObservationRecord
	for _, v := range want {
		got, err := s.PredecessorObservation(t.Context(), v.Owner, v.ID)
		if err != nil {
			t.Fatal("migration lost observation", v.ID, err)
		}
		out = append(out, got)
	}
	return out
}

func migrationCycleRows(t *testing.T, s *Store) []json.RawMessage {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), `SELECT json_array(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome,exit_code,cause,before_digest,after_digest,patch_digest,patch_size,patch_files,patch_state) FROM assist_cycles ORDER BY run_id,seq`)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	var result []json.RawMessage
	for rows.Next() {
		var raw string
		requireOK(t, rows.Scan(&raw))
		result = append(result, json.RawMessage(raw))
	}
	requireOK(t, rows.Err())
	return result
}

func (f *migrationFixture) projectAssistStepCounts() error {
	if f.Assistance.Count == 0 {
		return nil
	}
	if int64(len(f.Assistance.Cycles)) != f.Assistance.Count {
		return fmt.Errorf("schema %d fixture has incomplete cycle projection evidence", f.Schema)
	}
	f.Assistance.StepCounts = map[string]int64{}
	f.Assistance.StepOutcomes = map[string]string{}
	f.Assistance.StepCycles = map[string]model.AssistCycle{}
	for _, cycle := range f.Assistance.Cycles {
		f.Assistance.LastSequence = max(f.Assistance.LastSequence, cycle.Sequence)
		f.Assistance.StepCounts[cycle.Step]++
		f.Assistance.StepOutcomes[cycle.Step] = cycle.Outcome
		f.Assistance.StepCycles[cycle.Step] = model.AssistCycle{Step: cycle.Step, NativeUID: cycle.NativeUID, NodeID: cycle.NodeID, PodUID: cycle.PodUID, Generation: cycle.Generation, StartedAt: cycle.StartedAt, Outcome: cycle.Outcome}
	}
	return nil
}

func migrationIssues(ctx context.Context, s *Store) ([]model.Issue, error) {
	// The oracle also reads frozen source layouts before migration.
	tx, err := s.readers.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var number int
	if err := tx.QueryRowContext(ctx, `SELECT schema_number FROM protocol`).Scan(&number); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT value FROM issues ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	issues := []model.Issue{}
	for rows.Next() {
		var body string
		var issue model.Issue
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(body), &issue); err != nil {
			return nil, err
		}
		if number >= 28 {
			if err := readMemberships(ctx, tx, &issue); err != nil {
				return nil, err
			}
		} else {
			var legacy struct {
				Milestone *int64 `json:"milestone"`
			}
			if err := json.Unmarshal([]byte(body), &legacy); err != nil {
				return nil, err
			}
			if legacy.Milestone != nil {
				issue.Milestones = []int64{*legacy.Milestone}
			}
		}
		if err := readIssueLease(ctx, tx, &issue); err != nil {
			return nil, err
		}
		issue.View, issue.Delivery = "", ""
		issue.RunLive = false
		issues = append(issues, issue)
	}
	return issues, rows.Err()
}

func migrationIssueStates(number int, issues []model.Issue) []model.Issue {
	if number >= 23 {
		issues = append([]model.Issue{}, issues...)
	}
	if number >= 24 {
		for i := range issues {
			issues[i].Priority = issues[i].Priority.Default()
		}
	}
	return issues
}

func decodeMigrationFixture(metadata []byte) (migrationFixture, error) {
	var fixture migrationFixture
	if err := json.Unmarshal(metadata, &fixture); err != nil {
		return fixture, err
	}
	var legacy struct {
		Issues []struct {
			Milestone *int64 `json:"milestone"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(metadata, &legacy); err != nil {
		return fixture, err
	}
	for i, v := range legacy.Issues {
		if v.Milestone != nil {
			fixture.Issues[i].Milestones = []int64{*v.Milestone}
		}
	}

	if err := fixture.projectPurgeTime(); err != nil {
		return fixture, err
	}
	return fixture, nil
}

// The frozen builders used one clock for the finish audit and the stored
// timestamp. Their receipt JSON predates the completion time field.
func (f *migrationFixture) projectPurgeTime() error {
	if f.Purge == nil || !f.Purge.Completed || !f.Purge.CompletedAt.IsZero() {
		return nil
	}
	for _, event := range f.Audit {
		if event.Action == "logs.purge.finish" && event.ResourceType == "run" && event.ResourceID == f.Purge.RunID {
			f.Purge.CompletedAt = event.CreatedAt
			return nil
		}
	}
	return fmt.Errorf("schema %d fixture has no purge completion audit", f.Schema)
}

func readMemberships(ctx context.Context, tx *sql.Tx, issue *model.Issue) error {
	rows, err := tx.QueryContext(ctx, `SELECT milestone_id FROM issue_milestones WHERE issue_id=? ORDER BY milestone_id`, issue.ID)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	issue.Milestones = nil
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return databaseError(err)
		}
		issue.Milestones = append(issue.Milestones, id)
	}
	return databaseError(rows.Err())
}

func legacyMigrationRunReader(t *testing.T, s *Store) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "projection.sqlite")
	_, err := s.writer.ExecContext(t.Context(), `VACUUM INTO ?`, path)
	requireOK(t, err)
	db := pool(path, "rw", s.options, 1)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), assistFixSchema)
	requireOK(t, err)
	return &Store{readers: db, options: s.options}
}
