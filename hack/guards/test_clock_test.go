package main

import (
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestShortFixtureClocks(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		finding    bool
	}{
		{"process", `ctx, cancel := context.WithTimeout(t.Context(), 750*clock.Millisecond); defer cancel(); cmd := exec.CommandContext(ctx, "fixture"); _ = cmd.Start()`, true},
		{"output", `ctx, cancel := context.WithTimeout(t.Context(), clock.Second); defer cancel(); _, _ = exec.CommandContext(ctx, "fixture").CombinedOutput()`, true},
		{"server", `timer := clock.NewTimer(clock.Second); defer timer.Stop(); server := httptest.NewServer(nil); server.Close()`, true},
		{"deadline", `ctx, cancel := context.WithDeadline(t.Context(), clock.Now().Add(2*clock.Second)); defer cancel(); _ = exec.CommandContext(ctx, "fixture").Run()`, true},
		{"ready", `server := httptest.NewServer(nil); defer server.Close(); timer := clock.NewTimer(clock.Second); defer timer.Stop()`, false},
		{"at threshold", `ctx, cancel := context.WithTimeout(t.Context(), 5*clock.Second); defer cancel(); _ = exec.CommandContext(ctx, "fixture").Run()`, false},
		{"synctest", `synctest.Test(t, func(t *testing.T) { <-clock.After(clock.Second); _ = exec.Command("fixture").Run() })`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "package a\nimport (\"context\"; \"net/http/httptest\"; \"os/exec\"; \"testing\"; \"testing/synctest\"; clock \"time\")\nfunc TestFixture(t *testing.T) {\n" + tc.body + "\n}\n"
			var want []int
			if tc.finding {
				want = []int{4}
			}
			if got := findShortClockLines(t, "fixture_test.go", body); !slices.Equal(got, want) {
				t.Fatalf("got timer lines %v, want %v", got, want)
			}
		})
	}
}

func TestTrackedFixturesKeepShortClocksAfterStartup(t *testing.T) {
	const root = "../.."
	tracked, err := exec.CommandContext(t.Context(), "git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatal("list tracked fixture sources", err)
	}
	for _, name := range strings.Split(string(tracked), "\x00") {
		if !strings.HasSuffix(name, "_test.go") {
			continue
		}
		for _, line := range findShortClockLines(t, filepath.Join(root, name), nil) {
			t.Errorf("%s:%d: [TEST-CLOCK] Start this clock after the process or server is ready, or give a hang guard 30 s.", name, line)
		}
	}
}

func findShortClockLines(t *testing.T, name string, body any) []int {
	t.Helper()
	positions := token.NewFileSet()
	node, err := parser.ParseFile(positions, name, body, 0)
	if err != nil {
		t.Fatal("parse fixture source", err)
	}
	return shortClockLines(source{name, node, positions})
}
