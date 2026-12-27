package installer_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/oberthci/oberth/internal/installer"
)

func TestPortableAuthenticatesThroughEOF(t *testing.T) {
	// Keep malformed-fixture tests small. The composed CLI tests use the full cost.
	recipient, err := age.NewScryptRecipient("synthetic pass")
	if err != nil {
		t.Fatal(err)
	}
	recipient.SetWorkFactor(10)
	var data bytes.Buffer
	writer, err := age.Encrypt(&data, recipient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Write(bytes.Repeat([]byte{25}, 128<<10)); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	raw := data.Bytes()
	damaged := bytes.Clone(raw)
	damaged[len(raw)-1] ^= 1
	for _, tc := range []struct {
		name             string
		file             []byte
		password, digest string
	}{
		{"wrong password", raw, "different", ""},
		{"wrong digest", raw, "synthetic pass", strings.Repeat("0", 64)},
		{"truncated", raw[:len(raw)-1], "synthetic pass", ""},
		{"appended", append(bytes.Clone(raw), 1), "synthetic pass", ""},
		{"same size", damaged, "synthetic pass", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "copy.age")
			if err := os.WriteFile(path, tc.file, 0600); err != nil {
				t.Fatal(err)
			}
			got, digest, err := installer.OpenPortable(t.Context(), path, []byte(tc.password), tc.digest)
			if err == nil || got != nil || digest != "" || strings.Contains(err.Error(), tc.password) {
				t.Fatal("unverified plaintext or credentials returned")
			}
		})
	}
}

func TestPortablePublicationStopsOnCancellationAndCollision(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "copy.age")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pass := []byte("synthetic pass")
	data := []byte("private payload")
	if _, err := installer.SavePortable(ctx, path, pass, data); err == nil {
		t.Fatal("cancelled backup succeeded")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("cancelled stage left files", err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := installer.SavePortable(t.Context(), path, pass, data); err == nil {
		t.Fatal("overwrote backup")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "keep" {
		t.Fatal("changed original", err)
	}
	link := path + ".link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := installer.OpenPortable(t.Context(), link, pass, ""); err == nil {
		t.Fatal("followed a backup link")
	}
}
