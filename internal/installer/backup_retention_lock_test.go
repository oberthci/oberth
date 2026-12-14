package installer_test

import (
	"os/exec"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/oberthci/oberth/internal/installer"
)

func TestDirectoryBackupReleasesLockWhileChildrenStart(t *testing.T) {
	source, options := backupFixture(t)
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var children sync.WaitGroup
	defer func() {
		close(stop)
		children.Wait()
	}()
	for range 3 {
		children.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_ = exec.CommandContext(t.Context(), "/bin/true").Run()
				}
			}
		})
	}
	config := installer.BackupConfig{Source: source, Options: options, Recipient: identity.Recipient().String(),
		Directory: t.TempDir(), Keep: 1, Now: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), DryRun: true}
	failed := 0
	for range 300 {
		if _, err := installer.Backup(t.Context(), config); err != nil {
			failed++
			if failed == 1 {
				t.Log(err)
			}
		}
	}
	if failed != 0 {
		t.Fatalf("directory lock outlived backup in %d of 300 attempts", failed)
	}
}
