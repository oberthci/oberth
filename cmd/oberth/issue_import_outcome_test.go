package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueImportCompleteFrameIsRefusedBeforeSend(t *testing.T) {
	app, _, diagnostic := fixture(t, fake.Bindings())
	calls := 0
	app.config.Transport = testTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, nil })
	path := filepath.Join(t.TempDir(), "unknown-uncertain-frame.jsonl")
	data := strings.Repeat(" ", apicontract.RequestBytes-60)
	raw, _ := json.Marshal(apicontract.IssueImportArgs{JSONL: data})
	if len(raw) > apicontract.RequestBytes {
		t.Fatal("arguments already exceed the limit")
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if app.run(t.Context(), []string{"issue", "import", path}) != 1 || calls != 0 {
		t.Fatal("oversized frame reached transport", calls)
	}
	text := strings.ReplaceAll(diagnostic.String(), path, "")
	if !strings.Contains(text, "1048576") || !strings.Contains(text, "No issues imported.") || strings.Contains(text, "unknown") || strings.Contains(text, "uncertain") {
		t.Fatal(diagnostic.String())
	}
}

func TestIssueImportDefiniteServerRefusalStaysDefinite(t *testing.T) {
	bindings := fake.Bindings()
	bindings.IssueImport.Handler = apicontract.HandlerFunc[apicontract.IssueImportArgs, stateport.IssueImportResult](func(context.Context, apicontract.Caller, apicontract.IssueImportArgs) (apicontract.Call[stateport.IssueImportResult], error) {
		return nil, publicerr.New(publicerr.InvalidInput, "This import was refused.", "Check the file and retry.", nil)
	})
	app, _, diagnostic := fixture(t, bindings)
	path := filepath.Join(t.TempDir(), "unknown-uncertain-refused.jsonl")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	if app.run(t.Context(), []string{"issue", "import", path}) != 1 {
		t.Fatal("refusal succeeded")
	}
	text := strings.ReplaceAll(diagnostic.String(), path, "")
	if !strings.Contains(text, "This import was refused.") || !strings.Contains(text, "No issues imported.") || strings.Contains(text, "unknown") || strings.Contains(text, "uncertain") {
		t.Fatal(text)
	}
}
