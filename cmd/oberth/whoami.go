package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/clientcert"
)

// whoami inspects public local files only. It does not authenticate to a server
// or infer live authorization from a saved certificate.
func whoami(s *flowSession, args []string) error {
	f := flowFlags("whoami")
	if _, err := parseFlow(f, args); err != nil {
		return err
	}
	if s.options.transport != (client.Options{}) {
		return usageProblems{"whoami reads a local profile; use --profile instead of transport overrides."}
	}
	name := *flagValue[string](f, "profile")
	if name == "" {
		name = s.app.env("OBERTH_PROFILE")
	}
	profile, dir, err := client.SelectedProfile(s.app.base, name)
	if err != nil {
		return flowError("whoami_metadata", nil)
	}
	if dir == "" {
		return flowError("whoami_profile", nil)
	}
	if !validWhoamiProfile(profile, dir) {
		return flowError("whoami_metadata", nil)
	}
	path := profile.AdminCert
	if path == "" {
		path = filepath.Join(dir, "admin.crt")
	}
	// Only the public certificate is inspectable. Metadata must not redirect
	// this read to a client key, including a key given a certificate suffix.
	if !publicWhoamiCertificate(path, profile.AdminKey) {
		return flowError("whoami_certificate", nil)
	}
	raw, err := client.ReadPublic(path)
	if err != nil {
		return flowError("whoami_certificate", nil)
	}
	cert, err := clientcert.ParseCertificate(raw)
	if err != nil || !validWhoamiName(cert.Subject.CommonName) {
		return flowError("whoami_certificate", err)
	}
	result := localIdentity{
		Source:  "local certificate; live scope and revocation not checked",
		Profile: filepath.Base(dir), ServerURL: profile.ServerURL,
		Identity: cert.Subject.CommonName, KeyFingerprint: clientcert.Pin(cert),
		ExpiresAt: cert.NotAfter.UTC().Format(time.RFC3339),
	}
	s.last, _ = json.Marshal(result)
	return s.fact("%s\nprofile: %s\nserver: %s\nidentity: %s\nkey fingerprint (SHA-256): %s\nexpires: %s", result.Source, result.Profile, result.ServerURL, result.Identity, result.KeyFingerprint, result.ExpiresAt)
}

func publicWhoamiCertificate(path, key string) bool {
	return filepath.Ext(path) == ".crt" && filepath.Clean(path) != filepath.Clean(key)
}

func validWhoamiProfile(profile client.Profile, dir string) bool {
	server, err := apicontract.ParseServerAddress(profile.ServerURL)
	return err == nil && server.Scheme == "https" && validWhoamiName(filepath.Base(dir))
}

func validWhoamiName(name string) bool {
	return name != "" && len(name) <= 256 && strings.TrimSpace(name) == name && !strings.ContainsAny(name, "\r\n\x00")
}

type localIdentity struct {
	Source         string `json:"source"`
	Profile        string `json:"profile"`
	ServerURL      string `json:"server_url"`
	Identity       string `json:"identity"`
	KeyFingerprint string `json:"key_fingerprint"`
	ExpiresAt      string `json:"expires_at"`
}
