package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestLiveCommitResumeHelpNamesParkedPush(t *testing.T) {
	app, out, errOut := fixture(t, fake.Bindings())
	if code := app.run(t.Context(), []string{"run", "resume", "--help"}); code != 0 {
		t.Fatal(code, errOut.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"Full fix commit at branch head.", "Commit, push without a run, then resume with the commit.", "--hold-generation"} {
		if !strings.Contains(text, want) {
			t.Fatal("missing live commit guidance", want, text)
		}
	}
}
