package main

import (
	"bytes"
	"context"
	"encoding/json"
	"filippo.io/age"
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/publicerr"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/strictjson"
	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestBackupLimitFlags(t *testing.T) {
	for _, name := range []string{"install", "backup", "upgrade"} {
		for _, value := range []int64{0, 2 << 30, stateport.HardMaxBytes, -1, stateport.HardMaxBytes + 1} {
			flags := installationFlags(name)
			if err := flags.Parse([]string{"--max-database-bytes", fmt.Sprint(value)}); err != nil {
				t.Fatal(err)
			}
			options, _, err := installationStateOptions(installationRequest{name: name, flags: flags})
			if (err == nil) != (value >= 0 && value <= stateport.HardMaxBytes) {
				t.Fatal(name, value, err)
			}
			if value > 0 && err == nil && options.MaxBytes != value {
				t.Fatal("flag lost", name, options)
			}
		}
	}
}

func TestBackupLimitChart(t *testing.T) {
	t.Parallel()
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []int64{0, 2 << 30, stateport.HardMaxBytes, -1, stateport.HardMaxBytes + 1} {
		values := map[string]any{"backup": map[string]any{"max_database_bytes": value}}
		files, err := installer.Render(ch, values, "oberth")
		if (err == nil) != (value >= 0 && value <= stateport.HardMaxBytes) {
			t.Fatal("chart bound", value, err)
		}
		if err != nil {
			continue
		}
		maps := renderedStatusMaps(t, files)
		cfg, err := decodeConfig([]byte(maps["oberth-server"].Data["server.json"]))
		if err != nil || cfg.Backup.MaxDatabaseBytes != value {
			t.Fatal("rendered bound lost", value, err)
		}
	}
}

func TestBackupLimitStrictConfigAndDefault(t *testing.T) {
	for _, raw := range []string{`{"max_database_bytes":-1}`, `{"max_database_bytes":4294967297}`, `{"max_database_bytes":1,"unknown":0}`, `{"max_database_bytes":1,"max_database_bytes":2}`, `{"max_database_bytes":1.5}`, `{}`} {
		body := strings.TrimSuffix(string(validConfig()), "}") + `,"backup":` + raw + `}`
		if _, err := decodeConfig([]byte(body)); err == nil {
			t.Fatal("invalid backup config accepted", raw)
		}
	}
	// Old config files remain compatible and select Options' unchanged 1 GiB default.
	cfg, err := decodeConfig(validConfig())
	if err != nil {
		t.Fatal(err)
	}
	limit, err := (stateport.Options{MaxBytes: cfg.Backup.MaxDatabaseBytes}).Limit()
	if err != nil || limit != stateport.DefaultMaxBytes {
		t.Fatal("default changed", limit, err)
	}
}

func TestBackupAndUpgradeSendRequestedBound(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := signedMaintenanceFixture(t)
		backup, _ := restoreDatabaseFixture(t)
		for _, name := range []string{"backup", "upgrade"} {
			checkBackupRequestedBound(t, name, f.session, backup)
		}
	})
}

func checkBackupRequestedBound(t *testing.T, name string, session installationSession, backup stateport.Backup) {
	t.Helper()
	flags := installationFlags(name)
	if err := flags.Parse([]string{"--max-database-bytes", "2097152"}); err != nil {
		t.Fatal(err)
	}
	session.request = installationRequest{name: name, flags: flags}
	var err error
	session.options, session.requestMaxBytes, err = installationStateOptions(session.request)
	if err != nil {
		t.Fatal(err)
	}
	// Later consumers use the captured request, even if the parser changes.
	if err := flags.Set("max-database-bytes", "1"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	session.app.config = client.Config{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var args apicontract.DatabaseBackupArgs
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			return nil, err
		}
		if r.URL.Path != "/api/admin/database-backup" || args.MaxDatabaseBytes != 2<<20 {
			t.Fatal("backup bound lost before producer", name, args)
		}
		var archive bytes.Buffer
		if _, err := backup.Snapshot(r.Context(), session.options, &archive); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/octet-stream"}}, Body: io.NopCloser(bytes.NewReader(archive.Bytes()))}, nil
	})}
	source, err := session.snapshotSource()
	if err != nil {
		t.Fatal(err)
	}
	maintenance := session.maintenance(source)
	_, err = maintenance.Source.Snapshot(t.Context(), maintenance.Options, io.Discard)
	source.close()
	if err != nil || calls != 1 {
		t.Fatal("requested bound did not reach backup", name, calls, err)
	}
}

func TestBackupSizeRefusalRendersWithoutDetail(t *testing.T) {
	backup, options := restoreDatabaseFixture(t)
	options.MaxBytes = 1
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	_, err = installer.Backup(t.Context(), installer.BackupConfig{Source: backup, Options: options, Recipient: identity.Recipient().String(), Path: filepath.Join(t.TempDir(), "backup.age")})
	if publicerr.Classify(err).Code() != publicerr.DatabaseTooLarge {
		t.Fatal("backup wrapper lost size refusal", err)
	}
	var diagnostic bytes.Buffer
	app := application{diagnostic: &diagnostic}
	if code := app.installationFailed(err, installationRequest{name: "backup", flags: installationFlags("backup")}); code != 1 {
		t.Fatal("refusal exit", code)
	}
	text := strings.Join(strings.Fields(diagnostic.String()), " ")
	for _, want := range []string{"database over backup limit", " bytes, limit 1;", "--max-database-bytes", "backup.max_database_bytes"} {
		if !strings.Contains(text, want) {
			t.Fatalf("ordinary CLI lost %q: %s", want, text)
		}
	}
	if strings.Contains(text, "damaged") || strings.Contains(text, "inconsistent") {
		t.Fatal("CLI claimed archive damage", text)
	}
}

func TestRestoreAndVerifyAlwaysUseHardDatabaseCeiling(t *testing.T) {
	for _, name := range []string{"restore", "backup verify"} {
		flags := installationFlags(name)
		if flags.Lookup("max-database-bytes") != nil {
			t.Fatal("consumer still exposes producer limit", name)
		}
		options, _, err := installationStateOptions(installationRequest{name: name, flags: flags})
		if err != nil || options.MaxBytes != stateport.HardMaxBytes {
			t.Fatal("consumer cannot accept every producer archive", name, options, err)
		}
		path := filepath.Join(t.TempDir(), "config.json")
		body := strings.TrimSuffix(string(validConfig()), "}") + `,"backup":{"max_database_bytes":1}}`
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := flags.Set("config", path); err != nil {
			t.Fatal(err)
		}
		options, _, err = installationStateOptions(installationRequest{name: name, flags: flags})
		if err != nil || options.MaxBytes != stateport.HardMaxBytes {
			t.Fatal("producer configuration reduced consumer ceiling", name, options, err)
		}
		if err := flags.Parse([]string{"--max-database-bytes", "1"}); err == nil {
			t.Fatal("removed consumer flag accepted", name)
		}
	}
}

func TestRestoreDatabaseUsesHardDatabaseCeiling(t *testing.T) {
	var destination string
	var options stateport.Options
	flags := restoreDatabaseFlags(&destination, &options)
	if flags.Lookup("max-database-bytes") != nil || options.MaxBytes != stateport.HardMaxBytes {
		t.Fatal("database restore ceiling or parser", options)
	}
	if err := flags.Parse([]string{"--max-database-bytes", "1"}); err == nil {
		t.Fatal("removed database restore flag accepted")
	}
}

func TestOldServerBackupLimitRefusalRendersWithoutDetail(t *testing.T) {
	const reason = "server too old for backup limit"
	const recovery = "copy the stopped database volume, then upgrade with --no-backup"
	var args struct{}
	decodeErr := strictjson.DecodeStrictObject([]byte(`{"max_database_bytes":2147483648}`), &args, apicontract.AdminBytes)
	if decodeErr == nil {
		t.Fatal("old admin route accepted a limit")
	}
	body, err := json.Marshal(publicerr.Classify(decodeErr))
	if err != nil {
		t.Fatal(err)
	}
	source := client.DatabaseBackupRefusal(body, 400, 2<<30, false)
	_, options := restoreDatabaseFixture(t)
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	_, err = installer.Backup(t.Context(), installer.BackupConfig{Source: refusedLimitSnapshot{source}, Options: options, Recipient: identity.Recipient().String(), Path: filepath.Join(t.TempDir(), "backup.age")})
	if publicerr.Classify(err).Reason() != reason {
		t.Fatal("backup wrapper lost compatibility refusal", err)
	}
	var diagnostic bytes.Buffer
	app := application{diagnostic: &diagnostic}
	if code := app.installationFailed(err, installationRequest{name: "upgrade", flags: installationFlags("upgrade")}); code != 1 {
		t.Fatal("refusal exit", code)
	}
	text := strings.Join(strings.Fields(diagnostic.String()), " ")
	for _, want := range []string{reason, recovery} {
		if !strings.Contains(text, want) {
			t.Fatal("ordinary CLI lost recovery", text)
		}
	}
}

type refusedLimitSnapshot struct{ err error }

func (s refusedLimitSnapshot) Snapshot(context.Context, stateport.Options, io.Writer) (stateport.BackupReport, error) {
	return stateport.BackupReport{}, s.err
}
