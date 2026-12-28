package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/secretstore"
	storefake "github.com/oberthci/oberth/internal/secretstore/fake"
	"github.com/oberthci/oberth/internal/service"
)

func TestPortablePasswordInputIsBoundedAndExact(t *testing.T) {
	for _, v := range []string{"", "x\ny", "x\n\n", "\r\n", "x\r", "x\x00", "x\r\ny", strings.Repeat("x", 4097)} {
		if pass, err := readPassword(t.Context(), strings.NewReader(v)); err == nil || pass != nil {
			t.Fatal("accepted invalid password input")
		}
	}
	for _, v := range []string{" x \r\n", " x \n", " x "} {
		if pass, err := readPassword(t.Context(), strings.NewReader(v)); err != nil || string(pass) != " x " {
			t.Fatal("modified password whitespace")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readPassword(ctx, strings.NewReader("private")); err == nil {
		t.Fatal("accepted interrupted input")
	}
}

func TestPortableModeRefusesMixedAuthorityBeforeInput(t *testing.T) {
	for _, args := range [][]string{
		{"backup", "--portable", "--in-cluster"},
		{"backup", "--print-schedule"},
		{"backup", "--export-issues"},
		{"backup", "--directory", "copies"},
		{"backup", "--database-only"},
		{"backup", "--with-history"},
		{"backup", "--only", "branches"},
		{"backup", "--only", ""},
		{"restore", "--from", "file", "--dry-run", "--only="},
		{"restore", "--from", "file", "--yes", "--profile", "new", "--sha256", "digest", "--only", ""},
		{"backup", "verify", "--from", "file", "--identity-file", "identity"},
		{"restore", "--from", "file", "--yes", "--profile", "new"},
		{"restore", "--from", "file", "--yes", "--profile", "new", "--accept-unverified-source", "--sha256", "bad"},
		{"restore", "--from", "file", "--yes", "--profile", "new", "--dry-run", "--accept-unverified-source"},
	} {
		app, out, _ := fixture(t, fake.Bindings())
		in := strings.NewReader("private")
		app.in = in
		if code := app.run(t.Context(), append(args, "--password-from-stdin")); code == 0 || out.Len() != 0 || in.Len() != len("private") {
			t.Fatal("mixed options reached private input", args)
		}
	}
}

func TestBlankComponentCannotSelectInstallationBackup(t *testing.T) {
	for _, args := range [][]string{{"backup", "--only="}, {"backup", "--only=", "--dry-run"}, {"restore", "--only", "", "--from", "file"}} {
		app, out, diagnostic := fixture(t, fake.Bindings())
		if app.run(t.Context(), args) == 0 || out.Len() != 0 || !strings.Contains(diagnostic.String(), "Invalid portable backup options.") {
			t.Fatalf("blank selector did not stop at option validation: %v %s", args, diagnostic)
		}
	}
}

func portableTestSecret() portableSecret {
	return portableSecret{
		Target: apicontract.SecretPutArgs{Repo: "origin/team/widget", Workflow: ".oberth/build.yaml", Step: "build", Secret: "registry/key"},
		Scope:  apicontract.SecretScope{Tier: "ci"}, Value: []byte("private test marker"),
	}
}

func portableTestHeader() portableHeader {
	return portableHeader{Format: portableFormat, Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func TestPortableStrictInventoryAndSafeReport(t *testing.T) {
	s := portableTestSecret()
	a := portableArchive{header: portableTestHeader(), secrets: []portableSecret{s}}
	a.header.Secrets = 1
	data, err := a.encode()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{
		bytes.Replace(data, []byte(portableFormat), []byte("other"), 1),
		bytes.Replace(data, []byte(`"issues":0`), []byte(`"issues":0,"issues":0`), 1),
		bytes.Replace(data, []byte(`"secrets":1`), []byte(`"secrets":0`), 1),
		bytes.Replace(data, []byte(`"tier":"ci"`), []byte(`"tier":"unknown"`), 1),
		bytes.Replace(data, []byte("registry/key"), []byte("../key"), 1),
		data[:len(data)-1], append(bytes.Clone(data), '\n'),
	} {
		var corrupt portableArchive
		if corrupt.decode(bad) == nil {
			t.Fatal("accepted an invalid inventory")
		}
		corrupt.clear()
	}
	var report portableReport
	if err = report.inventory(a); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "text"} {
		var out bytes.Buffer
		if err = report.print(&out, format); err != nil || !strings.Contains(out.String(), s.Target.Secret) ||
			bytes.Contains(out.Bytes(), s.Value) || strings.Contains(out.String(), base64.StdEncoding.EncodeToString(s.Value)) {
			t.Fatal("unsafe or incomplete inventory", err)
		}
	}
	a.secrets = append(a.secrets, s)
	a.header.Secrets++
	if _, err = a.encode(); err == nil {
		t.Fatal("accepted duplicate grants")
	}
}

func TestPortableRefusesSplitCIValues(t *testing.T) {
	s := portableTestSecret()
	accounts, err := service.SecretAccounts(s.Target, s.Scope)
	if err != nil || len(accounts) != 2 {
		t.Fatal(err)
	}
	backend := &storefake.Store{Resources: map[string]map[string]any{}}
	c, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	reader := secretstore.ExportReader{Client: c, Mount: "oberth", Token: []byte("synthetic")}
	for i, account := range accounts {
		path := "/oberth/steps/" + account + "/" + s.Target.Secret
		backend.Resources[path] = map[string]any{"value": base64.StdEncoding.EncodeToString([]byte{byte(i)})}
		if got, err := s.readValue(t.Context(), reader); err == nil || got != nil {
			t.Fatal("missing or divergent account was ignored")
		}
	}
}

func TestPortablePrivateTokenFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	flags := installationFlags("backup")
	if err := flags.Parse([]string{"--store-token-file", path}); err != nil {
		t.Fatal(err)
	}
	s := installationSession{request: installationRequest{name: "backup", flags: flags}}
	if err := s.readPortableValues(t.Context(), func(secretstore.ExportReader) error { t.Fatal("unsafe token used"); return nil }); err == nil {
		t.Fatal("accepted public token")
	}
}

func portableIssuePart(t *testing.T, record model.IssueImportRecord) string {
	t.Helper()
	var part bytes.Buffer
	enc := json.NewEncoder(&part)
	if err := enc.Encode(model.IssueImportHeader{Count: 1}); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(record); err != nil {
		t.Fatal(err)
	}
	return part.String()
}

func portableMilestoneParts(t *testing.T) portableArchive {
	t.Helper()
	h := portableTestHeader()
	h.Parts, h.Issues, h.Only = 2, 2, "issues"
	v := model.IssueImportRecord{ID: 1, Upstream: "origin", Title: "Goal", State: model.IssueOpen, CreatedAt: h.Created, Kind: model.IssueMilestone, Author: "source"}
	root := portableIssuePart(t, v)
	v.ID, v.Title, v.Kind, v.Milestones = 2, "Child", model.IssueManual, []int64{1}
	return portableArchive{header: h, parts: []string{root, portableIssuePart(t, v)}}
}

func TestPortableValidatesCrossPartMilestones(t *testing.T) {
	a := portableMilestoneParts(t)
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	a.parts[0], a.parts[1] = a.parts[1], a.parts[0]
	if a.validate() == nil {
		t.Fatal("accepted forward dependency")
	}
	a.parts[0] = a.parts[1]
	if a.validate() == nil {
		t.Fatal("accepted duplicate issue IDs across files")
	}
}
