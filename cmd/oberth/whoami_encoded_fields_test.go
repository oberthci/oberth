package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/client"
)

// Generated fixtures only; neither failures nor diagnostics print key material.
func TestWhoamiSingleLineKeyFields(t *testing.T) {
	der, err := x509.MarshalPKCS8PrivateKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	for _, mode := range [][]string{nil, {"--json"}, {"--detail"}, {"--json", "--detail"}} {
		for _, field := range []string{"server_path", "certificate_identity", "profile_name", "compact_pem_identity", "compact_pem_profile", "pem_marker_identity", "pem_marker_profile"} {
			t.Run(field+strings.Join(mode, " "), func(t *testing.T) {
				a, out, diagnostic, _ := whoamiFixture(t)
				corruptWhoamiEncodedField(t, &a, field, private)
				code := a.run(t.Context(), append([]string{"whoami"}, mode...))
				assertWhoamiNoSecrets(t, private, out.String()+diagnostic.String())
				if code == 0 || out.Len() != 0 || diagnostic.Len() == 0 {
					t.Fatal("whoami did not safely refuse credential-shaped fields", code)
				}
			})
		}
	}
}

func corruptWhoamiEncodedField(t *testing.T, a *application, field string, private []byte) {
	t.Helper()
	line := strings.Split(string(private), "\n")[1]
	compact := strings.ReplaceAll(string(private), "\n", "")
	dir := filepath.Join(a.base, "joined")
	profile := client.Profile{ServerURL: "https://oberth.invalid", Uplink: true}
	switch field {
	case "server_path":
		profile.ServerURL += "/" + line
	case "certificate_identity":
		writeWhoamiIdentity(t, dir, line)
	case "compact_pem_identity":
		writeWhoamiIdentity(t, dir, compact)
	case "pem_marker_identity":
		writeWhoamiIdentity(t, dir, "-----BEGIN PRIVATE KEY-----")
	case "profile_name", "compact_pem_profile", "pem_marker_profile":
		name := line
		if field == "compact_pem_profile" {
			name = compact
		}
		if field == "pem_marker_profile" {
			name = "-----BEGIN PRIVATE KEY-----"
		}
		newDir := filepath.Join(a.base, name)
		if err := os.Rename(dir, newDir); err != nil {
			t.Fatal(err)
		}
		dir = newDir
		a.env = func(string) string { return name }
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installation.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
