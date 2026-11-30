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
	"syscall"
	"testing"

	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/klog/v2"
)

func reviewChild(t *testing.T, mode string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestReviewChild$", "-test.timeout=45s")
	cmd.Env = append(os.Environ(), "OBERTH_REVIEW_CHILD="+mode)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	if err != nil && !errors.As(err, &exit) {
		t.Fatal("review child did not run", err)
	}
	return out.String(), diag.String(), code
}

func TestReviewChild(t *testing.T) {
	mode := os.Getenv("OBERTH_REVIEW_CHILD")
	if mode == "" {
		return
	}
	if mode == "serve" {
		app := libraryCommandApplication(t, "0")
		f := fixtureServer(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f.beforeCache = func(*composition) error {
			// Transient library errors that client-go retries on its own.
			utilruntime.HandleError(fmt.Errorf("first transient: %w", io.ErrUnexpectedEOF))
			utilruntime.HandleError(errors.New("second transient: permission denied"))
			return nil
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
		code := app.runProcess(ctx, []string{"oberth", "serve", "--config", path})
		fmt.Printf("code=%d\nreports=%d\n", code, strings.Count(f.trace.String(), "A connection or service failed."))
		return
	}
	app := libraryCommandApplication(t, "0")
	inner := app.install
	app.install = func(ctx context.Context, r installationRequest, in io.Reader, out io.Writer) error {
		switch mode {
		case "klog-warning":
			klog.Warning("benign deprecation notice")
		case "errorstream-reset":
			utilruntime.HandleError(fmt.Errorf("an error occurred forwarding %d -> %d: %v", 41234, 8200, "error forwarding port 8200 to pod x: read tcp4 127.0.0.1:1->127.0.0.1:8200: read: "+syscall.ECONNRESET.Error()))
		case "concurrent-real-reset":
			utilruntime.HandleError(fmt.Errorf("error copying from remote stream to local connection: %w", syscall.ECONNRESET))
		}
		return inner(ctx, r, in, out)
	}
	code := app.runProcess(t.Context(), []string{"oberth", "backup"})
	fmt.Printf("code=%d\n", code)
}

func TestReviewServeTransientLibraryErrors(t *testing.T) {
	out, diag, code := reviewChild(t, "serve")
	if code != 0 || diag != "" {
		t.Fatal("serve child failed or leaked raw diagnostics", code, diag)
	}
	t.Logf("serve child stdout=%q stderr=%q", out, diag)
	if !strings.Contains(out, "code=0\n") {
		t.Error("clean serve shutdown changed exit status after transient library errors")
	}
	if !strings.Contains(out, "reports=2\n") {
		t.Error("serve did not surface every library error (later ones swallowed)")
	}
}

func TestReviewBenignWarningKeepsSuccess(t *testing.T) {
	for _, mode := range []string{"klog-warning", "errorstream-reset", "concurrent-real-reset"} {
		out, diag, code := reviewChild(t, mode)
		if code != 0 || diag != "" || !strings.Contains(out, "code=0\n") || !strings.Contains(out, "operation-completed") {
			t.Error("successful command changed exit status or wrote stderr", code, out, diag)
		}
		t.Logf("%s stdout=%q stderr=%q", mode, out, diag)
	}
}
