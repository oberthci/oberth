package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestInstallBackupBoundReachesReviewAndServer(t *testing.T) {
	t.Parallel()
	for _, selected := range []int64{0, 2 << 30, stateport.HardMaxBytes} {
		flags := installationFlags("install")
		archiveTestOK(t, flags.Parse([]string{"--max-database-bytes", fmt.Sprint(selected)}))
		choices := (installationRequest{name: "install", flags: flags}).choices()
		choices.Context = "chosen"
		engine, charts := offlineInstallEngine(t, t.TempDir())
		release, err := installer.LocalRelease("../../charts/oberth")
		archiveTestOK(t, err)
		plan, err := engine.Prepare(t.Context(), release, choices)
		archiveTestOK(t, err)
		defer plan.Close()
		want := selected
		if want == 0 {
			want = stateport.DefaultMaxBytes
		}
		cfg := renderedBackupConfig(t, charts.Previews[0])
		if cfg.Backup.MaxDatabaseBytes != want || selected != 0 && !strings.Contains(strings.Join(plan.Review(), "\n"), fmt.Sprintf("Backup database limit: %d bytes (saved;", want)) {
			t.Fatal("install lost persistent bound or review", selected, cfg.Backup, plan.Review())
		}
	}
}

// Apply a chosen bound, upgrade again without a new choice, then take a real
// SQLite snapshot through the HTTP producer with no per-backup override.
func TestBackupBoundPersistsThroughUpgradeAndLaterBackup(t *testing.T) {
	t.Parallel()
	f := signedMaintenanceFixture(t)
	m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
	for i, selected := range []string{"2097152", "", "0", "4194304"} {
		release, _ := signedInstallRelease(t, fmt.Sprintf("v0.30.%d", 25+i))
		flags := installationFlags("upgrade")
		if selected != "" {
			archiveTestOK(t, flags.Parse([]string{"--max-database-bytes", selected}))
		}
		choices := (installationRequest{name: "upgrade", flags: flags}).choices()
		choices.Context = "chosen"
		plan, err := m.PlanUpgrade(t.Context(), release, choices, installer.UpgradeOptions{NoBackup: true})
		archiveTestOK(t, err)
		defer plan.Plan.Close()
		_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
		archiveTestOK(t, err)
		want := int64(2 << 20)
		if i == 3 {
			want = 4 << 20
		}
		applied := f.charts.Applies[len(f.charts.Applies)-1]
		cfg := renderedBackupConfig(t, applied)
		if cfg.Backup.MaxDatabaseBytes != want {
			t.Fatalf("upgrade %d lost saved bound: got %d, want %d", i, cfg.Backup.MaxDatabaseBytes, want)
		}
		var rows settingsRows
		rows.origins = cfg.Installation.Origins
		rows.server(cfg, serverRuntime{})
		found := false
		for _, row := range rows.values {
			if row.Name == apicontract.SettingBackupMaxBytes {
				found = row.Value == fmt.Sprint(want) && row.Source == "chosen"
			}
		}
		if !found {
			t.Fatal("status lost effective bound or its origin", rows.values)
		}
		takeDefaultBackup(t, f.session, cfg)
	}
}

func renderedBackupConfig(t *testing.T, request installer.ChartRequest) serverConfig {
	t.Helper()
	files, err := installer.Render(request.Chart, request.Values, request.Namespace)
	archiveTestOK(t, err)
	cfg, err := decodeConfig([]byte(renderedStatusMaps(t, files)["oberth-server"].Data["server.json"]))
	archiveTestOK(t, err)
	return cfg
}

func takeDefaultBackup(t *testing.T, session installationSession, cfg serverConfig) {
	t.Helper()
	database, options := restoreDatabaseFixture(t)
	options.MaxBytes = cfg.Backup.MaxDatabaseBytes
	calls := 0
	streams := &apifake.Streams{Archive: func(ctx context.Context, _ apicontract.Caller, args apicontract.DatabaseBackupArgs) (io.ReadCloser, error) {
		calls++
		if args.MaxDatabaseBytes != 0 {
			t.Error("later backup sent an override", args)
		}
		var data bytes.Buffer
		_, err := database.Snapshot(ctx, options, &data)
		return io.NopCloser(bytes.NewReader(data.Bytes())), err
	}}
	session.app.config = client.Config{Transport: backupLimitTestTransport(t, streams)}
	session.request = installationRequest{name: "backup", flags: installationFlags("backup")}
	var err error
	session.options, session.requestMaxBytes, err = installationStateOptions(session.request)
	archiveTestOK(t, err)
	archiveTestOK(t, session.request.flags.Set("out", filepath.Join(t.TempDir(), "later.age")))
	archiveTestOK(t, session.request.flags.Set("database-only", "true"))
	var output bytes.Buffer
	archiveTestOK(t, session.backup(t.Context(), &output))
	if calls != 1 || !strings.Contains(output.String(), "Backup:") {
		t.Fatal("later backup failed", calls, output.String())
	}
}

func TestBackupStatusResolvesZeroToDefault(t *testing.T) {
	var rows settingsRows
	rows.server(serverConfig{}, serverRuntime{})
	for _, row := range rows.values {
		if row.Name == apicontract.SettingBackupMaxBytes {
			if row.Value != fmt.Sprint(stateport.DefaultMaxBytes) {
				t.Fatal("status reports sentinel instead of effective bound", row)
			}
			return
		}
	}
	t.Fatal("backup bound missing from status")
}

func TestDriftedBackupReleaseRendersCauseAndRemedy(t *testing.T) {
	t.Parallel()
	f := signedMaintenanceFixture(t)
	previous := f.charts.History.Deployed
	foreign := previous
	foreign.Number = 6
	foreign.Kind = "foreign"
	foreign.Values = nil
	f.charts.History = installer.History{Latest: foreign, Deployed: foreign, Choices: previous, Foreign: []int{6}}
	database, options := restoreDatabaseFixture(t)
	_, err := f.session.engine.BackupInstallation(t.Context(), installer.BackupConfig{Source: database, Options: options, Recipient: f.session.profile.BackupRecipient, Path: filepath.Join(t.TempDir(), "refused.age")})
	var diagnostic bytes.Buffer
	app := application{diagnostic: &diagnostic}
	flags := installationFlags("backup")
	archiveTestOK(t, flags.Parse([]string{"--detail"}))
	if code := app.installationFailed(err, installationRequest{name: "backup", flags: flags}); code != 1 {
		t.Fatal("drift accepted", code, err)
	}
	text := strings.Join(strings.Fields(diagnostic.String()), " ")
	for _, want := range []string{"Release oberth/oberth revision 6 was not applied by Oberth.", "Run oberth upgrade", "re-apply the saved installation settings"} {
		if !strings.Contains(text, want) {
			t.Fatalf("drift refusal lost %q: %s", want, text)
		}
	}
	if strings.Contains(text, "Installation backup is incomplete.") {
		t.Fatal("bare incomplete refusal", text)
	}
}
