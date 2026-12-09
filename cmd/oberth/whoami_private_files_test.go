package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/client"
)

func whoamiModes() [][]string {
	return [][]string{nil, {"--json"}, {"-o", "json"}, {"--detail"}, {"--json", "--detail"}, {"-o", "json", "--detail"}}
}

func writeWhoamiProfile(t *testing.T, dir string, profile client.Profile) {
	t.Helper()
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installation.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestWhoamiPrivateFilesDoNotAffectOutput(t *testing.T) {
	t.Parallel()
	for _, mode := range whoamiModes() {
		for _, selected := range []string{"joined", "operator"} {
			t.Run(selected+strings.Join(mode, " "), func(t *testing.T) {
				a, _, _, private := whoamiFixture(t)
				paths := whoamiPrivatePaths(t, a.base, private)
				args := append([]string{"whoami", "--profile", selected}, mode...)
				output := func() string { return whoamiOutput(t, a, args) }
				want := output()
				assertWhoamiNoSecrets(t, private, want)
				for _, path := range paths {
					checkWhoamiPrivateReplacement(t, path, want, output)
				}
				if output() != want {
					t.Fatal("unreadable private files changed whoami output")
				}
			})
		}
	}
}

func whoamiPrivatePaths(t *testing.T, base string, private []byte) []string {
	t.Helper()
	var paths []string
	for _, name := range []string{"joined", "operator"} {
		dir := filepath.Join(base, name)
		profile := client.Profile{Identity: "saved-" + name, Scope: []string{"origin/team/widget"}, ServerURL: "https://oberth.invalid", AdminKey: filepath.Join(dir, "client.key"), CAFile: filepath.Join(dir, "ca.crt"), KnownHosts: filepath.Join(dir, "known_hosts")}
		if name == "operator" {
			profile.AdminCert = filepath.Join(dir, "versioned.crt")
		}
		writeWhoamiProfile(t, dir, profile)
		for _, file := range []string{"client.key", "admin.key", "push.key", "token", "admin.crt", "versioned.crt", "ca.crt", "known_hosts"} {
			path := filepath.Join(dir, file)
			if err := os.WriteFile(path, private, 0600); err != nil {
				t.Fatal("fixture write failed")
			}
			paths = append(paths, path)
		}
	}
	return paths
}

func whoamiOutput(t *testing.T, a application, args []string) string {
	t.Helper()
	out, diagnostic := &bytes.Buffer{}, &bytes.Buffer{}
	a.out, a.diagnostic = out, diagnostic
	if code := a.run(t.Context(), args); code != 0 || diagnostic.Len() != 0 {
		t.Fatal("whoami failed", code)
	}
	return out.String()
}

func checkWhoamiPrivateReplacement(t *testing.T, path, want string, output func() string) {
	t.Helper()
	key, _ := renewalKey(t)
	garbage := make([]byte, 97)
	if _, err := rand.Read(garbage); err != nil {
		t.Fatal(err)
	}
	for _, replacement := range [][]byte{key, garbage} {
		if err := os.WriteFile(path, replacement, 0600); err != nil {
			t.Fatal(err)
		}
		got := output()
		if got != want {
			t.Fatal("private file replacement changed whoami output")
		}
		assertWhoamiNoSecrets(t, key, got)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
}

func TestWhoamiAcceptsLongPublicMetadata(t *testing.T) {
	t.Parallel()
	for _, mode := range whoamiModes() {
		for _, field := range []string{"server_path", "identity", "profile_name"} {
			t.Run(field+strings.Join(mode, " "), func(t *testing.T) {
				const name = "continuousintegration"
				a, out, diagnostic, private := whoamiFixture(t)
				dir := filepath.Join(a.base, "joined")
				profile := client.Profile{ServerURL: "https://oberth.invalid"}
				switch field {
				case "server_path":
					profile.ServerURL += "/" + name
				case "identity":
					profile.Identity = name
				case "profile_name":
					newDir := filepath.Join(a.base, name)
					if err := os.Rename(dir, newDir); err != nil {
						t.Fatal(err)
					}
					dir = newDir
					a.env = func(string) string { return name }
				}
				writeWhoamiProfile(t, dir, profile)
				if code := a.run(t.Context(), append([]string{"whoami"}, mode...)); code != 0 || !strings.Contains(out.String(), name) || diagnostic.Len() != 0 {
					t.Fatal("whoami refused legitimate long metadata", code)
				}
				assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
			})
		}
	}
}
