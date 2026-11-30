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
	restfullog "github.com/emicklei/go-restful/v3/log"
	"github.com/go-sql-driver/mysql"
	"github.com/modern-go/concurrent"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc/grpclog"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/klog/v2"
)

func TestLibraryBackendsReportFailuresWithoutRawRecords(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"std-log", "slog", "klog", "klog-legacy", "klog-warning", "runtime", "runtime-context", "argo", "logrus", "grpc", "live-reset", "unknown-private", "attrs", "concurrent", "otel", "restful", "executor", "mysql", "grpc-warning"} {
		t.Run(backend, func(t *testing.T) {
			out, diagnostic := libraryProcess(t, backend)
			if !strings.Contains(out, "operation-failed") || !strings.Contains(diagnostic, "Library ") {
				t.Fatal("unreturned library failure was hidden", out, diagnostic)
			}
			if strings.Contains(diagnostic, "private-token") || strings.Contains(diagnostic, "Unhandled Error") || strings.Contains(diagnostic, "level=") {
				t.Fatal("raw dependency record escaped", diagnostic)
			}
			lines := strings.Split(strings.TrimSpace(diagnostic), "\n")
			if len(lines) != 2 || len([]rune(lines[0])) > 40 || len([]rune(lines[1])) > 120 {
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
		"restful":    func(context.Context) { restfullog.Print("stream failed: unexpected EOF") },
		"executor":   func(context.Context) { concurrent.ErrorLogger.Print("stream failed: unexpected EOF") },
		"mysql":      func(context.Context) { mysql.NewConfig().Logger.Print("stream failed: unexpected EOF") },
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
	diagnostics, ctx := app.libraryDiagnostics(t.Context())
	emit(ctx)
	if code := diagnostics.finish(0); code != 1 {
		t.Fatal("unreturned library error did not fail command", code)
	}
	_, _ = fmt.Fprintln(os.Stdout, "operation-failed")
	return true
}

func TestLibraryFatalLogsStayBounded(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"std-fatal", "klog-fatal", "grpc-fatal", "logrus-fatal", "argo-fatal"} {
		_, diagnostic := libraryProcess(t, mode)
		lines := strings.Split(strings.TrimSpace(diagnostic), "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "Library ") || len([]rune(lines[0])) > 40 || len([]rune(lines[1])) > 120 {
			t.Fatal("fatal library error escaped the product boundary", mode, diagnostic)
		}
	}
}

func TestLibraryTeardownFollowsFinalFailure(t *testing.T) {
	t.Parallel()
	_, diagnostic := libraryProcess(t, "failure-and-close")
	if !strings.Contains(diagnostic, "Library stream ended early.") || !strings.Contains(diagnostic, "Library connection was reset.") {
		t.Fatal("failed command suppressed its teardown cause", diagnostic)
	}
}
