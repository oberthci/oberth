package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/clientcert/issuer"
)

func whoamiFixture(t *testing.T) (application, *bytes.Buffer, *bytes.Buffer, []byte) {
	t.Helper()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	ca, key := authority(t, now)
	private, csr := renewalKey(t)
	authority, err := issuer.Load(ca, key, rand.Reader, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	cert, _, err := authority.Issue("agent-one", csr, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	for _, name := range []string{"joined", "operator"} {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		profile := client.Profile{ServerURL: "https://oberth.invalid", Uplink: name == "joined"}
		if name == "operator" {
			profile.AdminCert = filepath.Join(dir, "versioned.crt")
		}
		operatorCert, _, err := authority.Issue("operator", csr, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(profile)
		for path, value := range map[string][]byte{"installation.json": raw, "admin.crt": cert, "versioned.crt": operatorCert, "admin.key": private, "push.key": private, "token": []byte("private-bearer-marker")} {
			if err := client.WritePrivate(filepath.Join(dir, path), value); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Symlink("operator", filepath.Join(base, "current")); err != nil {
		t.Fatal(err)
	}
	out, diagnostic := &bytes.Buffer{}, &bytes.Buffer{}
	app := application{base: base, out: out, diagnostic: diagnostic, env: func(name string) string {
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
		for _, want := range []string{"agent-one", "joined", "https://oberth.invalid", "2026-12-03T13:00:00Z"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("whoami omitted %s", want)
			}
		}
		assertWhoamiFingerprint(t, a.base, out.String())
		assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
		if strings.Contains(strings.Join(args, " "), "json") {
			var result map[string]string
			if err := json.Unmarshal(out.Bytes(), &result); err != nil || len(result) != 6 || result["identity"] != "agent-one" || !strings.Contains(result["source"], "local certificate") {
				t.Fatal("whoami JSON has an unexpected public schema", err)
			}
		}
	}
}

func assertWhoamiFingerprint(t *testing.T, base, output string) {
	t.Helper()
	cert, err := client.ReadPublic(filepath.Join(base, "joined", "admin.crt"))
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := clientcert.ParseCertificate(cert)
	if err != nil || !strings.Contains(output, clientcert.Pin(leaf)) {
		t.Fatal("whoami omitted public key fingerprint", err)
	}
}

func TestWhoamiProfilePrecedenceAndDeclaredCertificate(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		env  string
		want string
	}{
		{"current", nil, "", "operator"},
		{"environment", nil, "joined", "agent-one"},
		{"flag", []string{"--profile", "operator"}, "joined", "operator"},
		{"equals flag", []string{"--profile=operator"}, "missing", "operator"},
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
			var result map[string]string
			if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["identity"] != tc.want {
				t.Fatal("whoami used the wrong certificate", err)
			}
			assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
		})
	}
}

func TestWhoamiWorksWithoutAnyPrivateCredential(t *testing.T) {
	a, out, diagnostic, private := whoamiFixture(t)
	for _, name := range []string{"admin.key", "push.key", "token"} {
		path := filepath.Join(a.base, "joined", name)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// An expired local certificate remains inspectable for renewal diagnosis.
	a.config.Now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	if code := a.run(t.Context(), []string{"whoami"}); code != 0 || !strings.Contains(out.String(), "agent-one") {
		t.Fatal("whoami needed private credentials or a current certificate", code, diagnostic.String())
	}
	assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
}

func TestWhoamiNeverOutputsKeyBytesOnRefusal(t *testing.T) {
	for _, mode := range [][]string{nil, {"--json"}, {"--detail"}, {"--json", "--detail"}} {
		for _, kind := range []string{"missing certificate", "malformed certificate", "key instead of certificate", "linked certificate", "unsafe certificate", "missing profile", "bad metadata", "no selection", "transport override", "arguments"} {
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
	path := filepath.Join(a.base, "joined", "admin.crt")
	switch kind {
	case "missing certificate":
		return nil, os.Remove(path)
	case "malformed certificate":
		return nil, os.WriteFile(path, append([]byte("malformed\n"), private...), 0600)
	case "key instead of certificate":
		return nil, os.WriteFile(path, private, 0600)
	case "linked certificate":
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		return nil, os.Symlink("admin.key", path)
	case "unsafe certificate":
		return nil, os.Chmod(path, 0666)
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
		if len(line) > 20 && !strings.HasPrefix(line, "-----") && strings.Contains(output, line) {
			t.Fatal("whoami disclosed encoded private key bytes")
		}
	}
}
