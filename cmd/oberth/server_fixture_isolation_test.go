package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestServerFixtureDatabaseCopiesAreIndependent(t *testing.T) {
	first, second := fixtureServer(t), fixtureServer(t)
	if first.config.DatabaseFile == second.config.DatabaseFile {
		t.Fatal("server fixtures share a writable database")
	}
	open := func(f *serverFixture) *store.Store {
		options := store.DefaultOptions(f.clock.Now)
		options.Protocol = f.config.Protocol
		db, err := store.Open(t.Context(), f.config.DatabaseFile, options)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		return db
	}
	one, two := open(first), open(second)
	action := stateport.Action{Actor: "operator"}
	if err := one.RecordAdministration(t.Context(), action, model.AuditAction{Action: "fixture.write", ResourceType: "installation"}); err != nil {
		t.Fatal(err)
	}
	written, _, err := one.Audit(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	untouched, _, err := two.Audit(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != len(untouched)+1 || written[len(written)-1].Action != "fixture.write" {
		t.Fatal("one fixture's write changed another fixture", len(written), len(untouched))
	}
}

func TestCompositionFixtureFilesLeaveDatabaseCreationToStartup(t *testing.T) {
	f := serverFixtureFiles(t)
	if _, err := os.Stat(f.config.DatabaseFile); !os.IsNotExist(err) {
		t.Fatal("composition fixture created a database before startup", err)
	}
	for _, path := range []string{f.config.Files.CACertificate, f.config.Files.CAPrivateKey, f.config.Files.SSHHostKey, f.config.Files.ForgeKey} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	other := serverFixtureFiles(t)
	checkPrivateFixtureKey(t, f.config.Files.SSHHostKey, other.config.Files.SSHHostKey)
}

func checkPrivateFixtureKey(t *testing.T, first, second string) {
	t.Helper()
	original, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(first, []byte("changed key"), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(second)
	if err != nil || !bytes.Equal(body, original) {
		t.Fatal("one fixture changed the key in another fixture", err)
	}
}
