package main

import (
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/store/storetest"
)

//nolint:gochecknoglobals // Fixture stores each get a private image of the empty default database.
var defaultFixtureDatabase = storetest.New(func(t *testing.T, path string) {
	db, err := store.Create(t.Context(), path, store.DefaultOptions(fake.NewClock().Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
})

func openDefaultFixtureStore(t *testing.T, path string, options store.Options) (*store.Store, error) {
	t.Helper()
	if err := os.Rename(defaultFixtureDatabase.Path(t), path); err != nil {
		return nil, err
	}
	return store.Open(t.Context(), path, options)
}
