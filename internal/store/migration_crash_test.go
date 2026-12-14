package store

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestProductionMigrationProcessCrash(t *testing.T) {
	if path := os.Getenv("OBERTH_MIGRATION_CRASH_DATABASE"); path != "" {
		crashDuringProductionMigration(t, path)
		return
	}
	path, fixture := migrationFixturePath(t, 22)
	executable, err := os.Executable()
	requireOK(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestProductionMigrationProcessCrash$")
	command.Env = append(os.Environ(), "OBERTH_MIGRATION_CRASH_DATABASE="+path)
	var diagnostic bytes.Buffer
	command.Stderr = &diagnostic
	output, err := command.StdoutPipe()
	requireOK(t, err)
	requireOK(t, command.Start())
	t.Cleanup(func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || line != "migration pending\n" {
		t.Fatal("child did not reach the uncommitted production step", err, diagnostic.String())
	}
	requireOK(t, command.Process.Kill())
	if err = command.Wait(); err == nil {
		t.Fatal("migration child was not killed")
	}
	db := pool(path, "rw", testOptions(), 1)
	requireOK(t, checkProtocol(t.Context(), db, stateport.Options{Schema: 22, Protocol: testOptions().Protocol}))
	requireOK(t, checkLayout(t.Context(), db, baseline22))
	requireOK(t, db.Close())
	for range 2 {
		s, err := Open(t.Context(), path, testOptions())
		requireOK(t, err)
		assertMigrationRecords(t, s, fixture)
		requireOK(t, checkProtocol(t.Context(), s.readers, backupOptions(s)))
		requireOK(t, s.Close())
	}
}

func crashDuringProductionMigration(t *testing.T, path string) {
	t.Helper()
	target := currentSchema()
	step := target.migrations[22]
	target.migrations[22] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		if _, err := os.Stdout.WriteString("migration pending\n"); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	s, err := open(ctx, path, testOptions(), target)
	if s != nil {
		err = errors.Join(err, s.Close())
	}
	t.Fatal("migration child returned before termination", err)
}
