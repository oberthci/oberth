package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSharedInstallerRemediesParseForEveryConsumer(t *testing.T) {
	// These shared ownership/history refusals can escape the installer through
	// maintenance operations, not just through the install parser.
	for _, command := range []string{"install", "backup", "upgrade", "rollback", "restore"} {
		for _, code := range []string{"installation-owner", "administrator-retained", "release-foreign", "namespace-installation"} {
			t.Run(command+"/"+code, func(t *testing.T) {
				err := installer.NewProblem(code, nil, "")
				assertSharedRemedyParses(t, command, installationFailure(err))
			})
		}
	}
}

func TestMaintenanceOwnerRemedyParses(t *testing.T) {
	for _, command := range []string{"backup", "upgrade", "rollback"} {
		t.Run(command, func(t *testing.T) {
			assertMaintenanceOwnershipRemedy(t, command, "installation-owner")
		})
	}
	for _, command := range []string{"backup", "upgrade"} {
		t.Run(command+"/retained", func(t *testing.T) {
			assertMaintenanceOwnershipRemedy(t, command, "administrator-retained")
		})
	}
}

func assertMaintenanceOwnershipRemedy(t *testing.T, command, code string) {
	t.Helper()
	f := signedMaintenanceFixture(t)
	if command == "rollback" {
		upgradeSignedFixture(t, &f)
	}
	cluster := f.session.engine.Cluster.Client
	secret, err := cluster.CoreV1().Secrets("oberth").Get(t.Context(), "oberth-admin", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	secret.Data = nil
	if _, err := cluster.CoreV1().Secrets("oberth").Update(t.Context(), secret, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if code == "administrator-retained" {
		f.charts.History = installer.History{}
	}
	err = maintenanceOwnershipRefusal(t, f, command)
	var problem *installer.Problem
	if !errors.As(err, &problem) || problem.Code != code {
		t.Fatalf("expected %s refusal; got %v", code, err)
	}
	var diagnostic bytes.Buffer
	app := application{diagnostic: &diagnostic}
	if exit := app.installationFailed(err, installationRequest{name: command, flags: installationFlags(command)}); exit != 1 {
		t.Fatalf("exit = %d", exit)
	}
	if !strings.Contains(strings.Join(strings.Fields(diagnostic.String()), " "), problem.Remedy) {
		t.Fatal("rendered diagnostic omitted the remedy", &diagnostic)
	}
	assertSharedRemedyParses(t, command, installationFailure(err))
}

func maintenanceOwnershipRefusal(t *testing.T, f signedMaintenance, command string) error {
	t.Helper()
	maintenance := installer.Maintenance{Engine: f.session.engine, Options: f.session.options,
		ReleaseFiles: func(context.Context, string) (fs.FS, error) { return os.DirFS(f.previous), nil },
	}
	switch command {
	case "backup":
		_, err := f.session.engine.BackupInstallation(t.Context(), installer.BackupConfig{Source: &installationSnapshot{}, Options: f.session.options, Path: filepath.Join(t.TempDir(), "archive.age")})
		return err
	case "upgrade":
		flags := installationFlags(command)
		if err := flags.Parse([]string{"--version", "v0.30.25", "--release-dir", f.target}); err != nil {
			t.Fatal(err)
		}
		release, err := installationRelease(t.Context(), installationRequest{name: command, flags: flags})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := maintenance.PlanUpgrade(t.Context(), release, f.session.choices, installer.UpgradeOptions{NoBackup: true})
		if plan != nil {
			plan.Plan.Close()
		}
		return err
	case "rollback":
		return maintenance.Rollback(t.Context())
	default:
		t.Fatal("unknown maintenance command", command)
		return nil
	}
}
