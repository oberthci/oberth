//go:build linux

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkComposedAlreadyResumedCLI(t *testing.T, f *composedFixture, old, next stateport.Run) {
	t.Helper()
	var out, diagnostic bytes.Buffer
	app := application{out: &out, diagnostic: &diagnostic, env: func(key string) string {
		if key == "OBERTH_URL" {
			return f.config.Public.URL
		}
		return ""
	}, config: client.Config{Now: f.deps.clock.Now, Transport: f.client(f.config.Listen.HTTPS, f.adminCertificate).Transport}}
	code := app.run(t.Context(), []string{"run", "resume", old.ID, "--commit", *next.CommitSHA})
	if code != 1 || !strings.Contains(diagnostic.String(), next.ID) || strings.Contains(diagnostic.String(), "Operation failed.") {
		t.Fatal("already-resumed CLI refusal", code, out.String(), diagnostic.String())
	}
}
