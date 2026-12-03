package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/client"
)

// Every byte comes from the existing generated test fixture, never user credentials.
func TestWhoamiOutputFieldsNeverContainKeyBytes(t *testing.T) {
	for _, mode := range [][]string{nil, {"--json"}, {"--detail"}, {"--json", "--detail"}} {
		for _, field := range []string{"server_url", "certificate_identity", "certificate_error_path", "profile_error_path", "profile_name"} {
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
	profile := client.Profile{ServerURL: "https://oberth.invalid", Uplink: true}
	switch field {
	case "server_url":
		profile.ServerURL = string(private)
	case "certificate_identity":
		writeWhoamiIdentity(t, dir, string(private))
	default:
		// This deterministic fixture's full encoded key fits one filename.
		der, err := x509.MarshalPKCS8PrivateKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
		if err != nil {
			t.Fatal(err)
		}
		private = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		line := strings.Split(string(private), "\n")[1]
		if strings.Contains(line, "/") {
			t.Fatal("fixture key line contains path separator")
		}
		switch field {
		case "certificate_error_path":
			profile.AdminCert = filepath.Join(dir, "missing-"+line)
		case "profile_error_path":
			a.env = func(string) string { return "missing-" + line }
		case "profile_name":
			name := string(private)
			a.env = func(string) string { return name }
		}
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installation.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if field == "profile_name" {
		if err := os.Rename(dir, filepath.Join(a.base, string(private))); err != nil {
			t.Fatal(err)
		}
	}
	return private
}

func writeWhoamiIdentity(t *testing.T, dir, identity string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	cert := &x509.Certificate{SerialNumber: big.NewInt(9), Subject: pkix.Name{CommonName: identity}, NotBefore: now, NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "admin.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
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
