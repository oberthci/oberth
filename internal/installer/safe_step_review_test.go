package installer_test

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallReviewNamesSafeNextSteps(t *testing.T) {
	f := setup(t)
	p := prepare(t, f)
	text := strings.Join(p.Review(), "\n")
	for _, want := range []string{
		"Namespaces: serve in oberth (restricted new), run in oberth-runs (baseline new).",
		"Files: save installation.json, admin identity, CA, SSH trust and recovery keys.",
		"run oberth backup after installation.",
		"Native tuning: use target release defaults; see --detail.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("review omits %q\n%s", want, text)
		}
	}
}

func TestBackupReminderNamesPublicKeyFile(t *testing.T) {
	f := setup(t)
	result := apply(t, f, prepare(t, f))
	want := "Copy backup_public_key from " + filepath.Join(f.dir, "installation.json") + " off this machine too."
	if !strings.Contains(result.BackupReminder, want) {
		t.Fatal("backup reminder does not name its file")
	}
	for _, key := range []string{result.Profile.BackupPublicKey, result.Profile.BackupRecipient} {
		if key != "" && strings.Contains(result.BackupReminder, key) {
			t.Fatal("backup reminder prints a key")
		}
	}
}
