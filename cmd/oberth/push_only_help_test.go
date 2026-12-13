package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestPushReadsKeepDailyCLIGroup(t *testing.T) {
	app, out, diagnostic := fixture(t, fake.Bindings())
	if app.run(t.Context(), []string{"help"}) != 0 {
		t.Fatal(diagnostic.String())
	}
	_, daily, ok := strings.Cut(out.String(), "Daily use:\n")
	if !ok {
		t.Fatal("daily help missing")
	}
	daily, _, _ = strings.Cut(daily, "Administration:\n")
	for _, name := range []string{"commit status", "commit wait", "log", "run get", "run list", "run wait", "issue get", "issue append", "run hold list", "run hold exec", "run resume", "run patch"} {
		if !strings.Contains(daily, name+": ") {
			t.Error("CI read moved out of daily help", name)
		}
	}
	for _, name := range []string{"uplink add", "run purge"} {
		if strings.Contains(daily, name+": ") {
			t.Error("administration moved into daily help", name)
		}
	}
}
