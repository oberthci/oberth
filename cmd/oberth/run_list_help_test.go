package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestRunListHelpNamesViewsAndLiveHolds(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	if app.run(t.Context(), []string{"run", "list", "--help"}) != 0 {
		t.Fatal("run list help failed", out.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"all, running, held, failed-today or passed-today", "running excludes open cycles.",
		"--held (boolean): Runs with live assistance holds.",
		"--after (string): Page newer runs by cursor.",
		"--query (string): All words in repo, branch, message, run ID or commit.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("run list help omits %q: %s", want, text)
		}
	}
}
