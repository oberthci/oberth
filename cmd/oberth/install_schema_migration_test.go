package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestUpgradeSchema6ThroughVerifiedBackupAndServerOpen(t *testing.T) {
	t.Parallel()
	f := restoreClusterFixture(t)
	previous, directory := signedInstallSchema(t, "v0.30.24", 6)
	f.release = previous
	installRestoreSource(t, f)
	path := previousUpgradeDatabase(t)
	options := stateport.Options{Schema: 6, Protocol: stateport.DefaultProtocol()}
	source := previousUpgradeSource(t, path, options)
	m := installer.Maintenance{Engine: f.engine, Source: source, Options: options,
		ReleaseFiles: func(context.Context, string) (fs.FS, error) { return os.DirFS(directory), nil }}
	target, _ := signedInstallSchema(t, "v0.30.25", store.Schema)
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	before := upgradeDatabaseRows(t.Context(), t, path)
	opened := 0
	// Server startup owns migration; a client's readiness probe only observes it.
	f.engine.Charts = schemaMigrationChart{ChartPort: f.charts, start: func() error {
		if len(f.charts.Applies) != 2 {
			t.Fatal("server started before the upgrade chart apply")
		}
		if upgradeDatabaseRows(t.Context(), t, path)[0] != "6" {
			t.Fatal("backup migrated the live database")
		}
		opened++
		s, err := store.Open(t.Context(), path, store.DefaultOptions(f.engine.Now))
		if err != nil {
			return err
		}
		return s.Close()
	}}
	f.engine.CheckEndpoint = func(ctx context.Context, _ installer.Profile) error {
		if opened != 1 {
			t.Fatal("readiness checked before server migration completed")
		}
		return ctx.Err()
	}
	result, err := m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
	if err != nil {
		t.Fatal("schema-6 upgrade refused before server migration", err)
	}
	if opened != 1 || result.BackupPath == "" || result.Upgrade.From != "v0.30.24" || result.Upgrade.To != "v0.30.25" {
		t.Fatal("upgrade omitted its verified backup or server open")
	}
	assertUpgradedDatabase(t, f, path, before)
	assertSchemaRollbackUnchanged(t, m, f, path)
}

// schemaMigrationChart finishes fake server startup before readiness is probed.
type schemaMigrationChart struct {
	installer.ChartPort
	start func() error
}

func (c schemaMigrationChart) Apply(ctx context.Context, r installer.ChartRequest) error {
	if err := c.ChartPort.Apply(ctx, r); err != nil {
		return err
	}
	return c.start()
}

func assertUpgradedDatabase(t *testing.T, f restoreCluster, path string, before []string) {
	t.Helper()
	for range 2 {
		s, err := store.Open(t.Context(), path, store.DefaultOptions(f.engine.Now))
		if err != nil {
			t.Fatal("migration repeated or could not reopen", err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	after := upgradeDatabaseRows(t.Context(), t, path)
	if after[0] != fmt.Sprint(store.Schema) || !reflect.DeepEqual(before[1:], after[1:]) {
		t.Fatal("upgrade changed records, binding or audit history")
	}
}

// Use the retained prior-code database, without opening it in the new store.
func previousUpgradeDatabase(t *testing.T) string {
	t.Helper()
	return previousSchemaDatabase(t, 6)
}

func previousSchemaDatabase(t *testing.T, schema int) string {
	t.Helper()
	root := fmt.Sprintf("../../internal/store/testdata/migrations/schema%d", schema)
	file, err := os.Open(root + ".sqlite.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	zipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer zipped.Close()
	body, err := io.ReadAll(zipped)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := os.ReadFile(root + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var provenance struct{ SHA256 string }
	if err = json.Unmarshal(metadata, &provenance); err != nil || fmt.Sprintf("%x", sha256.Sum256(body)) != provenance.SHA256 {
		t.Fatal("prior-code fixture digest differs", err)
	}
	path := filepath.Join(t.TempDir(), "state.sqlite")
	if err = os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func previousUpgradeSource(t *testing.T, path string, options stateport.Options) *installationSnapshot {
	t.Helper()
	backup, err := store.NewBackup(path)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://server.oberth.ci"}, Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/admin/database-backup" {
			t.Fatal("upgrade did not request the native database backup")
		}
		var archive bytes.Buffer
		if _, err := backup.Snapshot(r.Context(), options, &archive); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/octet-stream"}}, Body: io.NopCloser(bytes.NewReader(archive.Bytes()))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	inspector, err := store.NewBackup(filepath.Join(t.TempDir(), "inspection.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	return &installationSnapshot{remote: remote, inspector: inspector}
}

func upgradeDatabaseRows(ctx context.Context, t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	resolver := upgradeRowResolver(t, ctx, db, path)
	var result []string
	for _, query := range []string{
		`SELECT CAST(schema_number AS TEXT) FROM protocol`,
		`SELECT identity,domain FROM protocol`,
		`SELECT sequence,id,repo_id,ref,status,release,origin,summary,admission,findings,revision,
evidence_complete,evidence_sequence,evidence_expected,evidence_received,step_count,steps_planned_exact,steps_pending,
steps_queued,steps_running,steps_passed,steps_failed,steps_skipped,steps_unknown FROM runs`, `SELECT * FROM issues`, `SELECT * FROM repositories`,
		`SELECT * FROM authority_grants`, `SELECT * FROM audit`, `SELECT * FROM audit_head`,
	} {
		resolver.issues = query == "SELECT * FROM issues"
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values, pointers := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err = rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			resolver.resolve(ctx, t, columns, values)
			result = append(result, fmt.Sprint(values...))
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		if err = rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func assertSchemaRollbackUnchanged(t *testing.T, m installer.Maintenance, f restoreCluster, path string) {
	t.Helper()
	before := upgradeDatabaseRows(t.Context(), t, path)
	f.client.ClearActions()
	history, applies := f.charts.History, len(f.charts.Applies)
	if err := m.Rollback(t.Context()); err == nil {
		t.Fatal("rollback across database schemas succeeded")
	}
	if len(f.client.Actions()) != 0 || len(f.charts.Applies) != applies || !reflect.DeepEqual(history, f.charts.History) || !reflect.DeepEqual(before, upgradeDatabaseRows(t.Context(), t, path)) {
		t.Fatal("refused schema rollback changed the installation")
	}
}

type upgradePayloadRows struct {
	current *store.Store
	audit   map[int64]string
	issues  bool
}

func upgradeRowResolver(t *testing.T, ctx context.Context, db *sql.DB, path string) upgradePayloadRows {
	t.Helper()
	var number int
	if err := db.QueryRowContext(ctx, `SELECT schema_number FROM protocol`).Scan(&number); err != nil {
		t.Fatal(err)
	}
	resolver := upgradePayloadRows{audit: make(map[int64]string)}
	if number < 18 {
		return resolver
	}
	var err error
	resolver.current, err = store.Open(ctx, path, store.DefaultOptions(func() time.Time { return time.Unix(0, 0) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := resolver.current.Close(); err != nil {
			t.Error(err)
		}
	})
	var after int64
	for {
		actions, _, err := resolver.current.Audit(ctx, after, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range actions {
			resolver.audit[action.ID], after = action.Details, action.ID
		}
		if len(actions) < 200 {
			return resolver
		}
	}
}

// Keep every stored column. Payload fields compare public values; audit details
// remain exact bytes and all other fields (including hashes) compare as stored.
func (r upgradePayloadRows) resolve(ctx context.Context, t *testing.T, columns []string, values []any) {
	t.Helper()
	var id any
	for i, column := range columns {
		if column == "id" {
			id = values[i]
		}
	}
	for i, column := range columns {
		switch column {
		case "value":
			if r.issues {
				values[i] = upgradeIssueValue(t, values[i], r.current == nil)
			}
		case "admission":
			if values[i] != nil {
				values[i] = r.admission(ctx, t, id.(string), values[i])
			}
		case "details":
			if r.current != nil {
				details, ok := r.audit[id.(int64)]
				if !ok {
					t.Fatal("store omitted an audit row", id)
				}
				values[i] = details
			}
		}
	}
}

// Only the retired authored/derived fields change; retain every other JSON key.
func upgradeIssueValue(t *testing.T, value any, historical bool) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value.(string)), &fields); err != nil {
		t.Fatal(err)
	}
	if historical {
		var status, reason string
		if err := json.Unmarshal(fields["work_status"], &status); err != nil {
			t.Fatal(err)
		}
		if raw := fields["waiting_reason"]; raw != nil {
			if err := json.Unmarshal(raw, &reason); err != nil {
				t.Fatal(err)
			}
		}
		if status == "todo" || status == "active" || status == "waiting" && strings.TrimSpace(reason) == "" {
			fields["work_status"] = json.RawMessage(`""`)
		}
		delete(fields, "stale")
		delete(fields, "stale_active")
	}
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func (r upgradePayloadRows) admission(ctx context.Context, t *testing.T, id string, value any) []byte {
	t.Helper()
	var admission admissioncontract.PreparedView
	if r.current != nil {
		run, err := r.current.Run(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		admission = run.Admission
	} else {
		body, ok := value.([]byte)
		if !ok {
			body = []byte(value.(string))
		}
		if err := json.Unmarshal(body, &admission); err != nil {
			t.Fatal(err)
		}
	}
	body, err := json.Marshal(admission)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
