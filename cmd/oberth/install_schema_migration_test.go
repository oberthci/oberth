package main

import (
	"bytes"
	"cmp"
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

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestUpgradePreviousReleaseThroughVerifiedBackupAndServerOpen(t *testing.T) {
	t.Parallel()
	for _, prior := range []struct {
		version string
		schema  int
	}{{"v0.30.48", 22}, {"v0.30.58", 23}} {
		t.Run(prior.version, func(t *testing.T) { checkPreviousReleaseUpgrade(t, prior.version, prior.schema) })
	}
}

func checkPreviousReleaseUpgrade(t *testing.T, version string, schema int) {
	t.Helper()
	f := restoreClusterFixture(t)
	previous, directory := signedInstallSchema(t, version, schema)
	f.release = previous
	installRestoreSource(t, f)
	path := previousSchemaDatabase(t, schema)
	options := stateport.Options{Schema: schema, Protocol: stateport.DefaultProtocol()}
	source := previousUpgradeSource(t, path, options)
	m := installer.Maintenance{Engine: f.engine, Source: source, Options: options,
		ReleaseFiles: func(context.Context, string) (fs.FS, error) { return os.DirFS(directory), nil }}
	target, _ := signedInstallSchema(t, "v0.30.59", store.Schema)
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
		if upgradeDatabaseRows(t.Context(), t, path)[0] != fmt.Sprint(schema) {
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
		t.Fatal("previous-release upgrade refused before server migration", err)
	}
	if opened != 1 || result.BackupPath == "" || result.Upgrade.From != version || result.Upgrade.To != "v0.30.59" {
		t.Fatal("upgrade omitted its verified backup or server open")
	}
	assertUpgradedDatabase(t, f, path, before)
	if schema < store.Schema {
		assertSchemaRollbackUnchanged(t, m, f, path)
	}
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
	assertUpgradePriorities(t, path)
	after := upgradeDatabaseRows(t.Context(), t, path)
	if after[0] != fmt.Sprint(store.Schema) || !reflect.DeepEqual(before[1:], after[1:]) {
		t.Fatal("upgrade changed records, binding or audit history")
	}
}

// Use the retained prior-code database, without opening it in the new store.
func previousUpgradeDatabase(t *testing.T) string {
	t.Helper()
	return previousSchemaDatabase(t, 22)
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
	var result []string
	for _, query := range []string{
		`SELECT CAST(schema_number AS TEXT) FROM protocol`,
		`SELECT identity,domain FROM protocol`,
		`SELECT sequence,id,repo_id,ref,status,release,origin,summary,admission,findings,revision,
evidence_complete,evidence_sequence,evidence_expected,evidence_received,step_count,steps_planned_exact,steps_pending,
steps_queued,steps_running,steps_passed,steps_failed,steps_skipped,steps_unknown FROM runs`, `SELECT id,revision,upstream,repo,state,value FROM issues`, `SELECT * FROM repositories`,
		`SELECT * FROM authority_grants`, `SELECT * FROM audit`, `SELECT * FROM audit_head`,
	} {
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
			normalizeUpgradeIssueColumns(t, query, columns, values)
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

func normalizeUpgradeIssueColumns(t *testing.T, query string, columns []string, values []any) {
	t.Helper()
	if query != "SELECT id,revision,upstream,repo,state,value FROM issues" {
		return
	}
	for i, col := range columns {
		if col == "value" {
			values[i] = upgradeIssueValue(t, values[i], true)
		}
	}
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

// Only the retired authored/derived fields change; retain every other JSON key.
func upgradeIssueValue(t *testing.T, value any, historical bool) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value.(string)), &fields); err != nil {
		t.Fatal(err)
	}
	fields["priority"] = json.RawMessage(cmp.Or(string(fields["priority"]), `"medium"`))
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

func assertUpgradePriorities(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var wrong int
	err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM issues WHERE priority!='medium' OR json_extract(value,'$.priority') IS NOT 'medium'`).Scan(&wrong)
	if err != nil || wrong != 0 {
		t.Fatal("upgrade did not set every priority to medium", wrong, err)
	}
}
