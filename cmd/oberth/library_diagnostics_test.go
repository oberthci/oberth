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
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"google.golang.org/grpc/grpclog"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/klog/v2"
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

func TestLibraryStreamFailureKeepsBoundedContext(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"stream-failure", "failed-after-close"} {
		out, diagnostic := libraryProcess(t, mode)
		contextLine := "Also seen: A connection or service problem."
		if !strings.Contains(out, "operation-failed") || !strings.Contains(diagnostic, contextLine) {
			t.Fatal("failed stream lost its context", diagnostic, out)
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
	args, want := libraryCommandCase(t, &app, mode)
	ctx := t.Context()
	if args[0] == "serve" {
		ctx, args = quietLibraryServer(t, &app, mode)
	}
	if code := app.runProcess(ctx, append([]string{"oberth"}, args...)); code != want {
		t.Fatal("unexpected command result", code, want)
	}
	if want != 0 {
		_, _ = fmt.Fprintln(os.Stdout, "operation-failed")
	}
	if strings.HasPrefix(mode, "serve-") {
		_, _ = fmt.Fprintln(os.Stdout, app.diagnostic)
	}
}

func libraryCommandCase(t *testing.T, app *application, mode string) ([]string, int) {
	t.Helper()
	args := []string{"backup"}
	want := 1
	switch {
	case strings.HasPrefix(mode, "success-"):
		librarySuccessObservation(app, mode)
		want = 0
	case strings.HasPrefix(mode, "serve-"):
		args, want = []string{"serve"}, 0
	case mode != "stream-failure" && mode != "failed-after-close":
		var i int
		if _, err := fmt.Sscan(mode, &i); err != nil || i < 0 || i >= len(quietLibraryCommands()) {
			t.Fatal("invalid command case", mode, err)
		}
		args, want = quietLibraryCommands()[i], 0
	}
	return args, want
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

func quietLibraryServer(t *testing.T, app *application, mode string) (context.Context, []string) {
	t.Helper()
	f := fixtureServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	f.beforeCache = func(*composition) error {
		var err error
		switch mode {
		case "serve-runtime":
			utilruntime.HandleError(fmt.Errorf("private-token first transient: %w", io.ErrUnexpectedEOF))
			utilruntime.HandleError(errors.New("private-token second transient"))
		case "serve-grpc":
			grpclog.Error("private-token transport failed")
		case "serve-grpc-warning":
			grpclog.Warning("private-token transport warning")
		default:
			err = resetLibraryStream(ctx, t, false)
		}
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

func librarySuccessObservation(app *application, mode string) {
	inner := app.install
	app.install = func(ctx context.Context, r installationRequest, in io.Reader, out io.Writer) error {
		var workers sync.WaitGroup
		defer workers.Wait()
		switch mode {
		case "success-klog-warning":
			klog.Warning("benign deprecation notice")
		case "success-errorstream-reset":
			utilruntime.HandleError(fmt.Errorf("an error occurred forwarding 41234 -> 8200: %w", syscall.ECONNRESET))
		case "success-concurrent-real-reset":
			workers.Go(func() {
				utilruntime.HandleError(fmt.Errorf("error copying from remote stream to local connection: %w", syscall.ECONNRESET))
			})
		}
		return inner(ctx, r, in, out)
	}
}

func TestLibraryServeReportsEveryRecord(t *testing.T) {
	t.Parallel()
	checkLibraryServeRecords(t, "serve-runtime", 2)
}

func TestLibraryGrpcServeReportsOnce(t *testing.T) {
	t.Parallel()
	checkLibraryServeRecords(t, "serve-grpc", 1)
}

func TestLibraryGrpcServeReportsWarningsOnce(t *testing.T) {
	t.Parallel()
	checkLibraryServeRecords(t, "serve-grpc-warning", 1)
}

func checkLibraryServeRecords(t *testing.T, mode string, want int) {
	t.Helper()
	out, diagnostic := libraryProcess(t, mode)
	if diagnostic != "" || strings.Contains(out, "private-token") || !strings.Contains(out, "operation-completed") {
		t.Fatal("serve failed or exposed a raw library record", out, diagnostic)
	}
	var count int
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, "A connection or service") {
			continue
		}
		stamp, rest, found := strings.Cut(strings.TrimPrefix(line, "time="), " ")
		_, err := time.Parse(time.RFC3339Nano, stamp)
		if !strings.HasPrefix(line, "time=") || !found || err != nil || rest != `level=WARN msg="A connection or service problem."` || len([]rune(line)) > 120 {
			t.Fatal("serve library record is not one bounded slog text line", line)
		}
		count++
	}
	if count != want {
		t.Fatal("serve did not report each accepted record once", count, want, out)
	}
}

func TestLibrarySuccessIgnoresWarningsAndResets(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"success-klog-warning", "success-errorstream-reset", "success-concurrent-real-reset"} {
		out, diagnostic := libraryProcess(t, mode)
		if diagnostic != "" || !strings.Contains(out, "operation-completed") {
			t.Fatal("successful operation changed outcome or wrote stderr", mode, out, diagnostic)
		}
	}
}
