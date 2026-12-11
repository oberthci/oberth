package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestRunListHelpNamesViewsAndRecordedHolds(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	if app.run(t.Context(), []string{"run", "list", "--help"}) != 0 {
		t.Fatal("run list help failed", out.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"all/history/running/held", "recorded open holds", "Select runs with a live assistance hold."} {
		if !strings.Contains(text, want) {
			t.Fatalf("run list help omits %q: %s", want, text)
		}
	}
}
