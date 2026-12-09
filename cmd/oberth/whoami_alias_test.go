package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWhoamiRefusesKeysAtInstallationPath(t *testing.T) {
	t.Parallel()
	for _, mode := range whoamiModes() {
		for _, kind := range []string{"symlink", "hardlink", "replaced content"} {
			t.Run(kind+strings.Join(mode, " "), func(t *testing.T) {
				a, _, _, private := whoamiFixture(t)
				path := filepath.Join(a.base, "joined", "installation.json")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				key := filepath.Join(a.base, "joined", "admin.key")
				var err error
				switch kind {
				case "symlink":
					err = os.Symlink(key, path)
				case "hardlink":
					err = os.Link(key, path)
				default:
					err = os.WriteFile(path, private, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				diagnostic := checkWhoamiAliasRefusal(t, a, append([]string{"whoami"}, mode...), private)
				if !strings.Contains(diagnostic, "Profile metadata is invalid.") {
					t.Fatal("unexpected refusal")
				}
			})
		}
	}
}

func TestWhoamiMetadataMustBeUnique(t *testing.T) {
	for _, mode := range whoamiModes() {
		a, _, _, private := whoamiFixture(t)
		path := filepath.Join(a.base, "joined", "installation.json")
		if err := os.Link(path, path+".copy"); err != nil {
			t.Fatal(err)
		}
		checkWhoamiAliasRefusal(t, a, append([]string{"whoami"}, mode...), private)
	}
}

func checkWhoamiAliasRefusal(t *testing.T, a application, args []string, private []byte) string {
	t.Helper()
	out, diagnostic := &bytes.Buffer{}, &bytes.Buffer{}
	a.out, a.diagnostic = out, diagnostic
	if code := a.run(t.Context(), args); code == 0 || out.Len() != 0 || diagnostic.Len() == 0 {
		t.Fatal("whoami did not refuse unsafe metadata", code)
	}
	assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
	return diagnostic.String()
}
