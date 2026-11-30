//go:build (linux || darwin) && store_integration

package main

import (
	"os"
	"testing"
)

func TestConditionStoreStartsWithUnwritableHome(t *testing.T) {
	home := t.TempDir()
	if err := os.Chmod(home, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0700) })
	t.Setenv("HOME", home)
	t.Chdir(home)
	startConditionStore(t)
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatal("store wrote to inherited HOME", entries, err)
	}
}
