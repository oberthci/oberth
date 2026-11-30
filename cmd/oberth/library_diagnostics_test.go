package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func quietLibraryCommands() [][]string {
	return [][]string{
		{"backup"}, {"backup", "--database-only"}, {"backup", "--dry-run"},
		{"backup", "verify", "--from", "backup.age"}, {"upgrade", "--dry-run"}, {"upgrade", "--yes"},
		{"install", "--dry-run"}, {"install", "--verify"}, {"rollback", "--dry-run"},
		{"restore", "--from", "backup.age", "--dry-run"}, {"restore", "--from", "backup.age", "--yes"},
		{"unseal"}, {"secret", "put", "fixture/value"}, {"secretstore", "setup"}, {"secretstore", "check"},
		{"secretstore", "exec", "--", "fixture"}, {"log", "run"}, {"serve"},
	}
}

func TestLibrarySuccessfulCommandsKeepStderrEmpty(t *testing.T) {
	t.Parallel()
	for i, args := range quietLibraryCommands() {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out, diagnostic := libraryProcess(t, fmt.Sprint(i))
			if diagnostic != "" || !strings.Contains(out, "operation-completed") {
				t.Fatal("successful operation wrote stderr or did not run", diagnostic, out)
			}
		})
	}
}

func TestLibraryStreamFailureKeepsBoundedCause(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"stream-failure", "failed-after-close"} {
		out, diagnostic := libraryProcess(t, mode)
		cause := "Library stream ended early."
		if mode == "failed-after-close" {
			cause = "Library connection was reset."
		}
		if !strings.Contains(out, "operation-failed") || !strings.Contains(diagnostic, cause) {
			t.Fatal("failed stream lost its cause", diagnostic, out)
		}
		for _, line := range strings.Split(strings.TrimSpace(diagnostic), "\n") {
			if len([]rune(line)) > 120 || strings.Contains(line, "Unhandled Error") {
				t.Fatal("unbounded library diagnostic escaped", diagnostic)
			}
		}
	}
}

func libraryProcess(t *testing.T, mode string) (string, string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLibraryCommandProcess$", "-test.timeout=45s")
	command.Env = append(os.Environ(), "OBERTH_TEST_LIBRARY_PROCESS="+mode)
	var out, diagnostic bytes.Buffer
	command.Stdout, command.Stderr = &out, &diagnostic
	err := command.Run()
	if strings.HasSuffix(mode, "-fatal") {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatal("fatal library call lost its failure exit", err, out.String(), diagnostic.String())
		}
	} else if err != nil {
		t.Fatal("library process harness failed", err, out.String(), diagnostic.String())
	}
	return out.String(), diagnostic.String()
}

func TestLibraryCommandProcess(t *testing.T) {
	mode := os.Getenv("OBERTH_TEST_LIBRARY_PROCESS")
	if mode == "" {
		return
	}
	if libraryLoggingProcess(t, mode) {
		return
	}
	app := libraryCommandApplication(t, mode)
	args := []string{"backup"}
	want := 1
	if mode != "stream-failure" && mode != "failed-after-close" {
		var i int
		if _, err := fmt.Sscan(mode, &i); err != nil || i < 0 || i >= len(quietLibraryCommands()) {
			t.Fatal("invalid command case", mode, err)
		}
		args, want = quietLibraryCommands()[i], 0
	}
	ctx := t.Context()
	if args[0] == "serve" {
		ctx, args = quietLibraryServer(t, &app)
	}
	if code := app.runProcess(ctx, append([]string{"oberth"}, args...)); code != want {
		t.Fatal("unexpected command result", code, want)
	}
	if want != 0 {
		_, _ = fmt.Fprintln(os.Stdout, "operation-failed")
	}
}

func libraryCommandApplication(t *testing.T, mode string) application {
	t.Helper()
	bindings := fake.Bindings()
	bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}}
	bindings.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(ctx context.Context) (apicontract.LogResult, error) {
		err := resetLibraryStream(ctx, t, false)
		return apicontract.LogResult{Content: "operation-completed\n", Meta: logcontract.Meta{}}, err
	}}
	app, _, _ := fixture(t, bindings)
	app.out, app.diagnostic = os.Stdout, os.Stderr
	oldEnvironment := app.env
	base := t.TempDir()
	app.env = func(name string) string {
		if name == "XDG_CONFIG_HOME" {
			return base
		}
		return oldEnvironment(name)
	}
	app.install = func(ctx context.Context, _ installationRequest, _ io.Reader, _ io.Writer) error {
		err := resetLibraryStream(ctx, t, mode == "stream-failure")
		if mode == "failed-after-close" {
			err = errors.New("operation refused")
		}
		if err == nil {
			_, _ = fmt.Fprintln(os.Stdout, "operation-completed")
		}
		return err
	}
	app.secretExec = app.install
	return app
}

func quietLibraryServer(t *testing.T, app *application) (context.Context, []string) {
	t.Helper()
	f := fixtureServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	f.beforeCache = func(*composition) error {
		err := resetLibraryStream(ctx, t, false)
		_, _ = fmt.Fprintln(os.Stdout, "operation-completed")
		return err
	}
	go func() {
		select {
		case <-f.trace.ready:
			cancel()
		case <-ctx.Done():
		}
	}()
	body, err := json.Marshal(f.config)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	app.server, app.diagnostic = &f.deps, f.trace
	return ctx, []string{"serve", "--config", path}
}
