package main

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every byte comes from the existing generated test fixture, never user credentials.
func TestWhoamiOutputFieldsNeverContainKeyBytes(t *testing.T) {
	t.Parallel()
	for _, mode := range [][]string{nil, {"--json"}, {"--detail"}, {"--json", "--detail"}} {
		for _, field := range []string{"server_url", "identity", "scope", "profile_name", "repository"} {
			t.Run(field+strings.Join(mode, " "), func(t *testing.T) {
				a, out, diagnostic, private := whoamiFixture(t)
				private = corruptWhoamiField(t, &a, field, private)
				code := a.run(t.Context(), append([]string{"whoami"}, mode...))
				assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
				if code == 0 || out.Len() != 0 || diagnostic.Len() == 0 {
					t.Fatal("whoami did not safely refuse malformed public fields", code)
				}
			})
		}
	}
}

func corruptWhoamiField(t *testing.T, a *application, field string, private []byte) []byte {
	t.Helper()
	dir := filepath.Join(a.base, "joined")
	switch field {
	case "profile_name":
		der, err := x509.MarshalPKCS8PrivateKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
		if err != nil {
			t.Fatal("fixture key generation failed")
		}
		private = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		a.env = func(string) string { return string(private) }
		if err := os.Rename(dir, filepath.Join(a.base, string(private))); err != nil {
			t.Fatal("fixture rename failed")
		}
	case "repository":
		a.git = func(_ context.Context, _ []string) (string, error) { return string(private), nil }
	default:
		path := filepath.Join(dir, "installation.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record map[string]any
		if err = json.Unmarshal(raw, &record); err != nil {
			t.Fatal(err)
		}
		if field == "scope" {
			record[field] = []string{string(private)}
		} else {
			record[field] = string(private)
		}
		raw, err = json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return private
}

func TestWhoamiAdvertisedOutputFlagWorks(t *testing.T) {
	a, out, diagnostic, _ := whoamiFixture(t)
	if code := a.run(t.Context(), []string{"help", "whoami"}); code != 0 {
		t.Fatal("help failed", code)
	}
	if strings.Contains(out.String(), "--o (string)") || !strings.Contains(out.String(), "-o json") {
		t.Error("help must advertise the supported -o json spelling")
	}
	flags := commandCatalogue()["whoami"].Flags
	if flags["-o"] != 1 {
		t.Error("catalogue omits supported -o json")
	}
	if _, exists := flags["--o"]; exists {
		t.Error("catalogue advertises unsupported --o")
	}
	out.Reset()
	diagnostic.Reset()
	if code := a.run(t.Context(), []string{"whoami", "-o", "json"}); code != 0 || !json.Valid(out.Bytes()) {
		t.Fatal("control -o json did not succeed", code)
	}
}
