package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestTimingSchema11RequiresPreUpgradeSchema6Restore(t *testing.T) {
	path := schema6Fixture(t)
	old := schemaDefinition{number: 6, baseline: baseline6}
	s, err := open(t.Context(), path, testOptions(), old)
	requireOK(t, err)
	requireOK(t, s.Close())
	storageCopy, err := os.ReadFile(path)
	requireOK(t, err)
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	assertSchema6Records(t, s)
	requireOK(t, s.Close())
	before, err := os.ReadFile(path)
	requireOK(t, err)
	_, err = open(t.Context(), path, testOptions(), old)
	requireCode(t, err, publicerr.SchemaRefused)
	after, err := os.ReadFile(path)
	requireOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("old reader modified newer schema on refusal")
	}
	destination := filepath.Join(t.TempDir(), "restored-schema6.sqlite")
	requireOK(t, os.WriteFile(destination, storageCopy, 0600))
	s, err = open(t.Context(), destination, testOptions(), old)
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	r, err := migrationRunForTest(t.Context(), s, "schema-six-run")
	requireOK(t, err)
	if !r.HasAdmission || r.Repo != "origin/team/repo" {
		t.Fatal("pre-upgrade storage copy lost accepted history")
	}
	probeMainSchema6(t, destination)
}
