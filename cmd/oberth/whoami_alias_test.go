package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/client"
)

func TestWhoamiRefusesPrivateFileAliases(t *testing.T) {
	for _, mode := range whoamiModes() {
		for _, alias := range []string{"hardlink", "case", "symlink", "private symlink"} {
			t.Run(alias+strings.Join(mode, " "), func(t *testing.T) {
				a, _, _, private := whoamiFixture(t)
				dir := filepath.Join(a.base, "joined")
				key, cert := whoamiPrivateAlias(t, dir, alias, private)
				writeWhoamiProfile(t, dir, client.Profile{ServerURL: "https://oberth.invalid", AdminCert: cert, AdminKey: key})
				public, err := os.ReadFile(filepath.Join(dir, "admin.crt"))
				if err != nil {
					t.Fatal(err)
				}
				checkWhoamiAliasReplacements(t, key, [][]byte{private, public, []byte("garbage")}, func() string {
					return checkWhoamiAliasRefusal(t, a, append([]string{"whoami"}, mode...), private)
				})
			})
		}
	}
}

func checkWhoamiAliasReplacements(t *testing.T, key string, contents [][]byte, refusal func() string) {
	t.Helper()
	var wantDiagnostic string
	for _, content := range contents {
		if err := os.WriteFile(key, content, 0600); err != nil {
			t.Fatal(err)
		}
		got := refusal()
		if wantDiagnostic != "" && got != wantDiagnostic {
			t.Fatal("private alias replacement changed refusal output")
		}
		wantDiagnostic = got
	}
}

func whoamiPrivateAlias(t *testing.T, dir, alias string, private []byte) (string, string) {
	t.Helper()
	key, cert := filepath.Join(dir, "private.crt"), filepath.Join(dir, "public.crt")
	if err := os.WriteFile(key, private, 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	switch alias {
	case "hardlink":
		err = os.Link(key, cert)
	case "case":
		cert = filepath.Join(dir, "PRIVATE.crt")
		keyInfo, statErr := os.Stat(key)
		if statErr != nil {
			t.Fatal(statErr)
		}
		certInfo, statErr := os.Stat(cert)
		if os.IsNotExist(statErr) {
			t.Skip("case-sensitive filesystem")
		}
		if statErr != nil || !os.SameFile(keyInfo, certInfo) {
			t.Fatal("fixture is not a case alias")
		}
	case "symlink":
		err = os.Symlink(key, cert)
	case "private symlink":
		if err := os.Rename(key, cert); err != nil {
			t.Fatal(err)
		}
		err = os.Symlink(cert, key)
	}
	if err != nil {
		t.Fatal(err)
	}
	return key, cert
}

func TestWhoamiPublicFilesMustBeUnique(t *testing.T) {
	for _, mode := range whoamiModes() {
		for _, file := range []string{"installation.json", "admin.crt"} {
			for _, target := range []string{"admin.key", "push.key", "client.key", "admin-old.key", "token", "public-copy"} {
				t.Run(file+"/"+target+strings.Join(mode, " "), func(t *testing.T) {
					a, private := whoamiLinkedPublicFile(t, file, target, os.Link)
					checkWhoamiAliasRefusal(t, a, append([]string{"whoami"}, mode...), private)
				})
			}
		}
	}
}

func TestWhoamiPublicFilesCannotBePrivateSymlinkTargets(t *testing.T) {
	for _, mode := range whoamiModes() {
		for _, file := range []string{"installation.json", "admin.crt"} {
			for _, target := range []string{"admin.key", "push.key", "client.key", "admin-old.key", "admin-old.key.tmp", "token"} {
				t.Run(file+"/"+target+strings.Join(mode, " "), func(t *testing.T) {
					a, private := whoamiLinkedPublicFile(t, file, target, os.Symlink)
					checkWhoamiAliasRefusal(t, a, append([]string{"whoami"}, mode...), private)
				})
			}
		}
	}
}

func whoamiLinkedPublicFile(t *testing.T, file, target string, link func(string, string) error) (application, []byte) {
	t.Helper()
	a, _, _, private := whoamiFixture(t)
	dir := filepath.Join(a.base, "joined")
	path := filepath.Join(dir, target)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := link(filepath.Join(dir, file), path); err != nil {
		t.Fatal(err)
	}
	return a, private
}

func TestWhoamiRequiresExactPublicFileNames(t *testing.T) {
	for _, mode := range whoamiModes() {
		for _, file := range []string{"installation.json", "admin.crt"} {
			t.Run(file+strings.Join(mode, " "), func(t *testing.T) {
				a, _, _, private := whoamiFixture(t)
				dir := filepath.Join(a.base, "joined")
				if err := os.Rename(filepath.Join(dir, file), filepath.Join(dir, strings.ToUpper(file))); err != nil {
					t.Fatal(err)
				}
				checkWhoamiAliasRefusal(t, a, append([]string{"whoami"}, mode...), private)
			})
		}
	}
}

func checkWhoamiAliasRefusal(t *testing.T, a application, args []string, private []byte) string {
	t.Helper()
	out, diagnostic := &bytes.Buffer{}, &bytes.Buffer{}
	a.out, a.diagnostic = out, diagnostic
	if code := a.run(t.Context(), args); code == 0 || out.Len() != 0 || diagnostic.Len() == 0 {
		t.Fatal("whoami accepted an alias of a private or non-unique public file", code)
	}
	assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
	return diagnostic.String()
}
