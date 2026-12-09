package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/client"
)

func whoamiFixture(t *testing.T) (application, *bytes.Buffer, *bytes.Buffer, []byte) {
	t.Helper()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	private, _ := renewalKey(t)
	base := t.TempDir()
	// TempDir permissions depend on umask; installed profile roots are private.
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"joined", "operator"} {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		profile := client.Profile{ServerURL: "https://oberth.invalid", Uplink: name == "joined"}
		if name == "operator" {
			profile.AdminCert = filepath.Join(dir, "versioned.crt")
		}
		profile.Identity, profile.Scope = "agent-one", []string{"origin/team/widget"}
		if name == "operator" {
			profile.Identity = "admin"
		}
		raw, _ := json.Marshal(profile)
		for path, value := range map[string][]byte{"installation.json": raw, "admin.crt": []byte("unused certificate"), "versioned.crt": []byte("unused versioned certificate"), "admin.key": private, "push.key": private, "token": []byte("private-bearer-marker")} {
			if err := client.WritePrivate(filepath.Join(dir, path), value); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Symlink("operator", filepath.Join(base, "current")); err != nil {
		t.Fatal(err)
	}
	out, diagnostic := &bytes.Buffer{}, &bytes.Buffer{}
	app := application{base: base, git: func(_ context.Context, args []string) (string, error) {
		if !slices.Equal(args, []string{"config", "--get", "oberth.repository"}) {
			t.Fatal("unexpected Git operation")
		}
		return "origin/team/widget", nil
	}, out: out, diagnostic: diagnostic, env: func(name string) string {
		if name == "OBERTH_PROFILE" {
			return "joined"
		}
		return ""
	}, config: client.Config{Now: func() time.Time { return now }, Transport: testTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("whoami contacted the server")
		return nil, nil
	})}}
	return app, out, diagnostic, private
}

func TestWhoamiReportsLocalSelectedIdentityWithoutKeys(t *testing.T) {
	for _, args := range [][]string{{"whoami"}, {"whoami", "--json"}, {"whoami", "-o", "json", "--detail"}} {
		a, out, diagnostic, private := whoamiFixture(t)
		if code := a.run(t.Context(), args); code != 0 || diagnostic.Len() != 0 {
			t.Fatal("whoami failed", code, diagnostic.String())
		}
		for _, want := range []string{"agent-one", "joined", "https://oberth.invalid", "origin/team/widget"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("whoami omitted %s", want)
			}
		}
		assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
		if strings.Contains(strings.Join(args, " "), "json") {
			checkWhoamiJSON(t, out.Bytes())
		}
	}
}

func checkWhoamiJSON(t *testing.T, raw []byte) {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil || len(result) != 5 || result["identity"] != "agent-one" || result["repository"] != "origin/team/widget" {
		t.Fatal("whoami JSON has an unexpected public schema", err)
	}
	scope, ok := result["scope"].([]any)
	if !ok || len(scope) != 1 || scope[0] != "origin/team/widget" {
		t.Fatal("whoami omitted its saved scope")
	}
}

func TestWhoamiProfilePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		env  string
		want string
	}{
		{"current", nil, "", "admin"},
		{"environment", nil, "joined", "agent-one"},
		{"flag", []string{"--profile", "operator"}, "joined", "admin"},
		{"equals flag", []string{"--profile=operator"}, "missing", "admin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, out, diagnostic, private := whoamiFixture(t)
			a.env = func(name string) string {
				if name == "OBERTH_PROFILE" {
					return tc.env
				}
				return "transport overrides do not select local profiles"
			}
			args := append([]string{"whoami", "--json"}, tc.args...)
			if code := a.run(t.Context(), args); code != 0 {
				t.Fatal("whoami failed", code, diagnostic.String())
			}
			var result map[string]any
			if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["identity"] != tc.want {
				t.Fatal("whoami used the wrong profile", err)
			}
			assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
		})
	}
}

func TestWhoamiWorksWithoutCertificatesOrPrivateCredentials(t *testing.T) {
	a, out, diagnostic, private := whoamiFixture(t)
	for _, name := range []string{"admin.crt", "versioned.crt", "ca.crt", "admin.key", "push.key", "token"} {
		path := filepath.Join(a.base, "joined", name)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// No certificate or credential is needed for saved metadata inspection.
	a.config.Now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	if code := a.run(t.Context(), []string{"whoami"}); code != 0 || !strings.Contains(out.String(), "agent-one") {
		t.Fatal("whoami needed a certificate or private credential", code, diagnostic.String())
	}
	assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
}

func TestWhoamiNeverOutputsKeyBytesOnRefusal(t *testing.T) {
	t.Parallel()
	for _, mode := range [][]string{nil, {"--json"}, {"--detail"}, {"--json", "--detail"}} {
		for _, kind := range []string{"missing metadata", "linked metadata", "unsafe metadata", "missing profile", "bad metadata", "no selection", "transport override", "arguments"} {
			t.Run(kind+strings.Join(mode, " "), func(t *testing.T) {
				a, out, diagnostic, private := whoamiFixture(t)
				args := append([]string{"whoami"}, mode...)
				extra, err := breakWhoamiFixture(&a, kind, private)
				if err != nil {
					t.Fatal(err)
				}
				args = append(args, extra...)
				if code := a.run(t.Context(), args); code == 0 || out.Len() != 0 || diagnostic.Len() == 0 {
					t.Fatal("whoami did not refuse invalid input", code)
				}
				assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
			})
		}
	}
}

func breakWhoamiFixture(a *application, kind string, private []byte) ([]string, error) {
	path := filepath.Join(a.base, "joined", "installation.json")
	switch kind {
	case "missing metadata":
		return nil, os.Remove(path)
	case "linked metadata":
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		return nil, os.Symlink("admin.key", path)
	case "unsafe metadata":
		return nil, os.Chmod(path, 0644)
	case "missing profile":
		return []string{"--profile", "absent"}, nil
	case "bad metadata":
		return nil, os.WriteFile(filepath.Join(a.base, "joined", "installation.json"), private, 0600)
	case "no selection":
		a.env = func(string) string { return "" }
		return nil, os.Remove(filepath.Join(a.base, "current"))
	case "transport override":
		return []string{"--client-key", filepath.Join(a.base, "joined", "admin.key")}, nil
	default:
		return []string{"unexpected"}, nil
	}
}

func TestWhoamiHelpAndCatalogueDescribeLocalInspection(t *testing.T) {
	a, out, diagnostic, private := whoamiFixture(t)
	if a.run(t.Context(), []string{"help", "whoami"}) != 0 || !strings.Contains(out.String(), "--profile") || strings.Contains(out.String(), "--client-key") {
		t.Fatal("whoami help advertises the wrong selection flags")
	}
	assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
	syntax, ok := commandCatalogue()["whoami"]
	if !ok || syntax.Flags["--profile"] != 1 || syntax.Flags["--json"] != 0 || !strings.Contains(syntax.Summary, "local") {
		t.Fatal("whoami is missing from the command catalogue")
	}
	if _, ok := syntax.Flags["--client-key"]; ok {
		t.Fatal("whoami catalogue advertises transport overrides")
	}
}

func assertWhoamiNoSecrets(t *testing.T, private []byte, output string) {
	t.Helper()
	for _, secret := range []string{string(private), "PRIVATE KEY", "private-bearer-marker"} {
		if strings.Contains(output, secret) {
			t.Fatal("whoami disclosed credential bytes")
		}
	}
	for _, line := range strings.Split(string(private), "\n") {
		if line != "" && !strings.HasPrefix(line, "-----") && strings.Contains(output, line) {
			t.Fatal("whoami disclosed encoded private key bytes")
		}
	}
}
