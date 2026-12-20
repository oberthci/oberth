package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/store"
)

func TestServeReportsStoreOpenRefusals(t *testing.T) {
	for _, tc := range []struct{ name, reason, remedy string }{
		{"newer", "Database schema is newer.", "Use the executable that supports this database version."},
		{"damaged", "database integrity verification failed", "Preserve the damaged database and select an independently verified recovery archive."},
		{"installation binding", "Database belongs to another installation.", "Use the installation this database belongs to."},
		{"read only", "Database cannot be written.", "Check the database path, mount and write permissions, then restart."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixtureServer(t)
			prepareRefusedDatabase(t, f, tc.name)
			err := serve(t.Context(), f.config, f.deps, f.trace)
			if err == nil {
				t.Fatal("server became ready")
			}
			var final bytes.Buffer
			code := (application{diagnostic: &final}).failedServer(err)
			for _, output := range []string{f.trace.String(), final.String()} {
				flat := strings.Join(strings.Fields(output), " ")
				if !strings.Contains(flat, tc.reason+" "+tc.remedy) || code == 0 {
					t.Errorf("startup code %d, want %q and %q, got %q", code, tc.reason, tc.remedy, output)
				}
				assertStorageOutputSafe(t, output)
			}
		})
	}
}

func assertStorageOutputSafe(t *testing.T, output string) {
	t.Helper()
	for _, secret := range []string{"private-fixture-value", "server-projected-token", "cannot open storage"} {
		if strings.Contains(output, secret) {
			t.Error("startup printed private detail or the generic storage message")
		}
	}
}

func prepareRefusedDatabase(t *testing.T, f *serverFixture, name string) {
	t.Helper()
	path := f.config.DatabaseFile
	switch name {
	case "newer":
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err = db.ExecContext(t.Context(), "DROP TRIGGER protocol_immutable; UPDATE protocol SET schema_number=?", store.Schema+1); err != nil {
			t.Fatal(err)
		}
	case "damaged":
		if err := os.WriteFile(path, []byte("private-fixture-value"), 0600); err != nil {
			t.Fatal(err)
		}
	case "installation binding":
		f.config.Protocol.AuditDomain = "private-fixture-value"
	case "read only":
		if err := os.Chmod(path, 0400); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	}
}
