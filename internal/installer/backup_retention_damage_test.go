package installer_test

import (
	"os"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/installer"
)

func TestRetentionPreservesHealthyCopiesOnDamage(t *testing.T) {
	for _, kind := range []string{"truncated", "same-size"} {
		t.Run(kind, func(t *testing.T) {
			checkDamagedRetention(t, kind)
		})
	}
}

func checkDamagedRetention(t *testing.T, kind string) {
	t.Helper()
	f := setup(t)
	installed := apply(t, f, prepare(t, f))
	installSnapshotFixture(t, f)
	source, opts := backupFixture(t)
	c := installer.BackupConfig{Source: source, Options: opts, Recipient: installed.Profile.BackupRecipient, Directory: t.TempDir(), Keep: 2}
	save := func(day int) (installer.Archive, error) {
		c.Now = time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)
		return f.engine.BackupInstallation(t.Context(), c)
	}
	first, err := save(1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := save(2)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(second.Path)
	if err != nil || len(data) < 64 {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if kind == "truncated" {
		data = data[:20]
	}
	if err = os.WriteFile(second.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
	third, err := save(3)
	if err == nil {
		t.Error("counted damaged ciphertext toward retention")
	}
	for _, path := range []string{first.Path, third.Path} {
		review := installer.RestoreReviewConfig{Path: path, IdentityPath: installed.Profile.BackupKey, PublicKey: installed.Profile.BackupPublicKey, Inspector: source, Options: opts}
		if _, err = installer.ReviewRestore(t.Context(), review); err != nil {
			t.Fatal("lost healthy backup", err)
		}
	}
	if _, err = os.Stat(second.Path); err != nil {
		t.Fatal("pruned damaged backup", err)
	}
}
