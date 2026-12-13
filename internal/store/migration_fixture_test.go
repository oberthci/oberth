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
	if err := json.Unmarshal(metadata, &fixture); err != nil {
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
	if f.Schema < 6 || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(f.SourceTree) || f.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) {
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
	if number >= 9 && !f.hasAssistEvidence() {
		return fmt.Errorf("schema %d fixture lacks cycle or retained history evidence", number)
	}
	if number == 7 && !f.hasObservationEvidence() {
		return fmt.Errorf("schema 7 fixture lacks observations or receive evidence")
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
	if number >= 13 && want.Run.Origin.HasAssistance() && want.Run.Origin.AssistanceExclusion.Reason == "" {
		// Frozen old-code oracles differ only by this deliberately added explanation.
		want.Run.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: "hold state unknown", Step: "(unknown)"}
		if len(want.Assistance.Cycles) > 0 {
			want.Run.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: "held", Step: want.Assistance.Cycles[0].Step}
		}
	}
	want.Issues = migrationIssueStates(number, want.Issues)
	runRead, auditRead := migrationRecordReaders(s, number)
	run, err := runRead(t.Context(), want.Run.ID)
	requireOK(t, err)
	repository, err := s.Repository(t.Context(), want.Repository.Canonical, nil)
	requireOK(t, err)
	issues, err := migrationIssues(t.Context(), s, number)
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
		if number < 18 {
			resolve = resolveMigrationPayloadJSON
		}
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
	_, err = s.ScopedIssue(t.Context(), stateport.IssueScope{}, 123456)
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
	for _, cycle := range f.Assistance.Cycles {
		f.Assistance.LastSequence = max(f.Assistance.LastSequence, cycle.Sequence)
		f.Assistance.StepCounts[cycle.Step]++
		f.Assistance.StepOutcomes[cycle.Step] = cycle.Outcome
	}
	return nil
}

// Frozen layouts are exercised through the migration decoder. Product readers
// intentionally support only digest references, even if a test opens an old layout.
func migrationRunForTest(ctx context.Context, s *Store, id string) (stateport.Run, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return stateport.Run{}, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := scanRunWith(ctx, tx, tx.QueryRowContext(ctx, runReadPrefix+"admission"+runReadSuffix, id), resolveMigrationPayloadJSON)
	if err == nil {
		err = readAssistHistory(ctx, tx, &r)
	}
	if err == nil && r.Origin.RerunOf != "" {
		err = readRerunAuthority(ctx, tx, &r)
	}
	return r, err
}

func migrationAuditForTest(ctx context.Context, s *Store, after int64, limit int) ([]model.AuditAction, stateport.AuditHead, error) {
	tx, err := s.auditReaders.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, stateport.AuditHead{}, err
	}
	defer func() { _ = tx.Rollback() }()
	head, err := verifyMigrationAudit(ctx, tx, s.options.Protocol.AuditDomain)
	if err != nil {
		return nil, head, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,actor,action,resource_type,resource_id,details,created_at,previous,hash FROM audit WHERE id>? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, head, err
	}
	defer rows.Close()
	actions := make([]model.AuditAction, 0)
	for rows.Next() {
		a, _, _, err := scanAuditWith(ctx, tx, rows, resolveMigrationPayloadJSON)
		if err != nil {
			return nil, head, err
		}
		actions = append(actions, a)
	}
	return actions, head, rows.Err()
}

func migrationRecordReaders(s *Store, number int) (func(context.Context, string) (stateport.Run, error), func(context.Context, int64, int) ([]model.AuditAction, stateport.AuditHead, error)) {
	if number >= 18 {
		return s.Run, s.Audit
	}
	return func(ctx context.Context, id string) (stateport.Run, error) { return migrationRunForTest(ctx, s, id) },
		func(ctx context.Context, after int64, limit int) ([]model.AuditAction, stateport.AuditHead, error) {
			return migrationAuditForTest(ctx, s, after, limit)
		}
}

// Historical fixture readers use the frozen issue representation before upgrade.
func migrationIssues(ctx context.Context, s *Store, number int) ([]model.Issue, error) {
	var leases int
	if err := s.readers.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name='issue_leases' AND type='table'`).Scan(&leases); err != nil {
		return nil, err
	}
	if leases != 0 {
		issues, err := s.Issues(ctx, nil, model.IssueFilter{Limit: 100})
		for i := range issues {
			issues[i].View = ""
			issues[i].RunLive = false
			issues[i].Delivery = ""
		}
		return issues, err
	}
	rows, err := s.readers.QueryContext(ctx, `SELECT value FROM issues ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	out := []model.Issue{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var raw string
		var v model.Issue
		if e := rows.Scan(&raw); e != nil {
			return e
		}
		if e := json.Unmarshal([]byte(raw), &v); e != nil {
			return e
		}
		out = append(out, v)
		return nil
	})
	return out, err
}

func migrationIssueStates(number int, issues []model.Issue) []model.Issue {
	if number >= 23 {
		issues = append([]model.Issue{}, issues...)
		for i := range issues {
			if issues[i].WorkStatus == "todo" || issues[i].WorkStatus == "active" {
				issues[i].WorkStatus = ""
			}
		}
	}
	return issues
}
