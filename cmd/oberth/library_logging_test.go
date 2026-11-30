package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/modern-go/concurrent"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc/grpclog"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/klog/v2"
)

func TestLibraryBackendsReportFailuresWithoutRawRecords(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"std-log", "slog", "klog", "klog-legacy", "klog-warning", "runtime", "runtime-context", "argo", "logrus", "grpc", "live-reset", "unknown-private", "attrs", "concurrent", "otel", "executor", "grpc-warning"} {
		t.Run(backend, func(t *testing.T) {
			out, diagnostic := libraryProcess(t, backend)
			if !strings.Contains(out, "operation-failed") || !strings.Contains(diagnostic, "Also seen: A connection or service problem.") {
				t.Fatal("unreturned library failure was hidden", out, diagnostic)
			}
			if strings.Contains(diagnostic, "private-token") || strings.Contains(diagnostic, "Unhandled Error") || strings.Contains(diagnostic, "level=") {
				t.Fatal("raw dependency record escaped", diagnostic)
			}
			lines := strings.Split(strings.TrimSpace(diagnostic), "\n")
			if len(lines) != 3 || len([]rune(lines[0])) > 40 || len([]rune(lines[1])) > 120 {
				t.Fatal("library failure did not use bounded refusal", diagnostic)
			}
		})
	}
}

func libraryLoggingProcess(t *testing.T, mode string) bool {
	app := application{diagnostic: os.Stderr}
	emitters := map[string]func(context.Context){
		"std-log":      func(context.Context) { log.Print("permission denied") },
		"slog":         func(context.Context) { slog.Error("stream failed", "err", io.ErrUnexpectedEOF) },
		"klog":         func(context.Context) { klog.ErrorS(io.ErrUnexpectedEOF, "stream failed") },
		"klog-legacy":  func(context.Context) { klog.Errorf("stream failed: %v", io.ErrUnexpectedEOF) },
		"klog-warning": func(context.Context) { klog.Warning("stream failed: unexpected EOF") },
		"runtime":      func(context.Context) { utilruntime.HandleError(io.ErrUnexpectedEOF) },
		"runtime-context": func(ctx context.Context) {
			utilruntime.HandleErrorWithContext(ctx, io.ErrUnexpectedEOF, "stream failed")
		},
		"argo": func(ctx context.Context) {
			logging.RequireLoggerFromContext(ctx).WithError(io.ErrUnexpectedEOF).Error(ctx, "stream failed")
		},
		"logrus":       func(context.Context) { logrus.WithError(io.ErrUnexpectedEOF).Error("stream failed") },
		"grpc":         func(context.Context) { grpclog.Error("stream failed: unexpected EOF") },
		"grpc-warning": func(context.Context) { grpclog.Warning("stream failed: unexpected EOF") },
		"live-reset":   func(context.Context) { utilruntime.HandleError(fmt.Errorf("live request: %w", syscall.ECONNRESET)) },
		"unknown-private": func(context.Context) {
			klog.ErrorS(errors.New("private-token must not escape"), "private-token", "payload", strings.Repeat("private-token", 1024))
		},
		"attrs": func(context.Context) {
			slog.With("err", io.ErrUnexpectedEOF).WithGroup("stream").Error("stream failed")
		},
		"failure-and-close": func(context.Context) {
			klog.ErrorS(io.ErrUnexpectedEOF, "stream failed")
			utilruntime.HandleError(fmt.Errorf("error copying from local connection to remote stream: %w", syscall.ECONNRESET))
		},
		"concurrent": func(context.Context) {
			var workers sync.WaitGroup
			for range 100 {
				workers.Go(func() { klog.ErrorS(io.ErrUnexpectedEOF, "stream failed") })
			}
			workers.Wait()
		},
		"otel":       func(context.Context) { otel.Handle(io.ErrUnexpectedEOF) },
		"executor":   func(context.Context) { concurrent.ErrorLogger.Print("stream failed: unexpected EOF") },
		"klog-fatal": func(context.Context) { klog.Exit("stream failed: unexpected EOF") },
		"std-fatal": func(context.Context) {
			log.Fatal("error copying from local connection to remote stream: connection reset by peer")
		},
		"grpc-fatal":   func(context.Context) { grpclog.Fatal("stream failed: unexpected EOF") },
		"logrus-fatal": func(context.Context) { logrus.WithError(io.ErrUnexpectedEOF).Fatal("stream failed") },
		"argo-fatal": func(ctx context.Context) {
			logging.RequireLoggerFromContext(ctx).WithFatal().WithError(io.ErrUnexpectedEOF).Error(ctx, "stream failed")
		},
	}
	emit, ok := emitters[mode]
	if !ok {
		return false
	}
	diagnostics, ctx := app.libraryDiagnostics(t.Context(), false)
	emit(ctx)
	code := app.failed(errors.New("operation refused"))
	if got := diagnostics.finish(code); got != code {
		t.Fatal("library record changed command exit status", got, code)
	}
	_, _ = fmt.Fprintln(os.Stdout, "operation-failed")
	return true
}

func TestLibraryFatalCallsKeepTheirExitStatus(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"std-fatal", "klog-fatal", "grpc-fatal", "logrus-fatal", "argo-fatal"} {
		t.Run(mode, func(t *testing.T) {
			_, diagnostic := libraryProcess(t, mode)
			bounded := "A connection or service problem.\n"
			if mode == "klog-fatal" || mode == "logrus-fatal" {
				if diagnostic != bounded {
					t.Fatal("fatal library call exited without its bounded message", diagnostic)
				}
			} else if diagnostic != "" && diagnostic != bounded {
				// These unstructured writers cannot distinguish Fatal from an
				// ordinary record before the library itself exits.
				t.Fatal("unstructured fatal call exposed an unbounded record", diagnostic)
			}
		})
	}
}

func TestLibraryFailureReportsOnlyOneContext(t *testing.T) {
	t.Parallel()
	_, diagnostic := libraryProcess(t, "failure-and-close")
	if strings.Count(diagnostic, "Also seen: ") != 1 || !strings.HasPrefix(diagnostic, "Command failed.\n") {
		t.Fatal("failed command lost its own refusal or reported multiple library contexts", diagnostic)
	}
}

func TestLibraryKnownFatalRecordsReportImmediately(t *testing.T) {
	for _, backend := range []string{"klog", "logrus-fatal", "logrus-panic"} {
		t.Run(backend, func(t *testing.T) {
			d := libraryDiagnostics{}
			writer := &libraryLockWriter{mu: &d.mu}
			d.app.diagnostic = writer
			if backend == "klog" {
				d.klogBuffer([]byte("F1130 private-token fatal record"))
			} else {
				level := logrus.FatalLevel
				if backend == "logrus-panic" {
					level = logrus.PanicLevel
				}
				if err := (libraryHook{diagnostics: &d}).Fire(&logrus.Entry{Level: level, Message: "private-token"}); err != nil {
					t.Fatal(err)
				}
			}
			if writer.locked || writer.body.String() != "A connection or service problem.\n" {
				t.Fatal("known fatal record lost immediate bounded output outside the state lock", writer.locked, writer.body.String())
			}
		})
	}
}
