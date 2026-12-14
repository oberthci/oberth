package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestLocalCommandsWithUnavailableConfiguration(t *testing.T) {
	for _, kind := range []string{"dangling", "unreadable-parent"} {
		t.Run(kind, func(t *testing.T) {
			unavailableConfiguration(t, kind)
			for _, args := range [][]string{{"version"}, {"help"}, {"init"}, {"check", "--local=.oberth/build.yaml"}} {
				a, _, diagnostic := fixture(t, fake.Bindings())
				a.env = func(string) string { return "" }
				a.directory = t.TempDir()
				if _, err := runGit(t.Context(), a.directory, "init"); err != nil {
					t.Fatal(err)
				}
				code := a.processEntry(t.Context(), append([]string{"oberth"}, args...))
				if args[0] != "check" && code != 0 {
					t.Errorf("%s: exit=%d: %s", args[0], code, diagnostic.String())
				}
				if strings.Contains(diagnostic.String(), "Cannot find the user configuration directory") {
					t.Errorf("%s required configuration: %s", args[0], diagnostic.String())
				}
			}
		})
	}
}

func unavailableConfiguration(t *testing.T, kind string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	target := filepath.Join(home, "missing")
	if kind == "unreadable-parent" {
		parent := filepath.Join(home, "private")
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(parent, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
		target = filepath.Join(parent, "config")
	}
	if err := os.Symlink(target, filepath.Join(home, ".config")); err != nil {
		t.Fatal(err)
	}
}
