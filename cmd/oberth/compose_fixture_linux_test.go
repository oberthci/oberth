package main

import (
	"os"
	"path/filepath"
	"testing"
)

func composeFixtureFromCopy(t *testing.T, binary string) *composedFixture {
	t.Helper()
	f := composeFixture(t, binary)
	if err := os.MkdirAll(filepath.Dir(f.config.DatabaseFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(serverFixtureDatabase.Path(t), f.config.DatabaseFile); err != nil {
		t.Fatal(err)
	}
	return f
}
