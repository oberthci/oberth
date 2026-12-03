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
		profile := client.Profile{ServerURL: "https://oberth.invalid", AdminKey: filepath.Join(dir, "client.key")}
		if name == "operator" {
			profile.AdminCert = filepath.Join(dir, "versioned.crt")
		}
		writeWhoamiProfile(t, dir, profile)
		if err := os.WriteFile(profile.AdminKey, private, 0600); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{"client.key", "admin.key", "push.key", "token"} {
			paths = append(paths, filepath.Join(dir, file))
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

func TestWhoamiCertificateCannotSelectPrivatePath(t *testing.T) {
	for _, mode := range whoamiModes() {
		for _, file := range []string{"admin.key", "push.key", "client.key", "client.pem", "private.crt"} {
			t.Run(file+strings.Join(mode, " "), func(t *testing.T) {
				a, _, _, _ := whoamiFixture(t)
				dir := filepath.Join(a.base, "joined")
				path := filepath.Join(dir, file)
				keyPath := filepath.Join(dir, "client.key")
				if file == "private.crt" {
					keyPath = dir + "/./" + file
				}
				writeWhoamiProfile(t, dir, client.Profile{ServerURL: "https://oberth.invalid", AdminCert: path, AdminKey: keyPath})
				checkWhoamiPrivateCertificate(t, a, append([]string{"whoami"}, mode...), path)
			})
		}
	}
}

func checkWhoamiPrivateCertificate(t *testing.T, a application, args []string, path string) {
	t.Helper()
	// A certificate at a private-key path must never be opened, even
	// when its contents would otherwise produce a valid identity.
	cert, err := os.ReadFile(filepath.Join(filepath.Dir(path), "admin.crt"))
	if err != nil {
		t.Fatal(err)
	}
	var wantDiagnostic string
	for _, content := range [][]byte{cert, []byte("garbage")} {
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		out, diagnostic := &bytes.Buffer{}, &bytes.Buffer{}
		a.out, a.diagnostic = out, diagnostic
		if code := a.run(t.Context(), args); code == 0 || out.Len() != 0 || diagnostic.Len() == 0 {
			t.Fatal("whoami accepted a private-key path as a certificate", code)
		}
		if wantDiagnostic != "" && diagnostic.String() != wantDiagnostic {
			t.Fatal("private file replacement changed refusal output")
		}
		wantDiagnostic = diagnostic.String()
	}
}

func TestWhoamiAcceptsLongPublicMetadata(t *testing.T) {
	for _, mode := range whoamiModes() {
		for _, field := range []string{"server_path", "certificate_identity", "profile_name"} {
			t.Run(field+strings.Join(mode, " "), func(t *testing.T) {
				const name = "continuousintegration"
				a, out, diagnostic, private := whoamiFixture(t)
				dir := filepath.Join(a.base, "joined")
				profile := client.Profile{ServerURL: "https://oberth.invalid"}
				switch field {
				case "server_path":
					profile.ServerURL += "/" + name
				case "certificate_identity":
					writeWhoamiIdentity(t, dir, name)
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
