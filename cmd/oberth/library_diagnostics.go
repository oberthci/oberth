package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"log/slog"
	"sync"

	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/go-logr/logr"
	"github.com/modern-go/concurrent"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc/grpclog"
	"k8s.io/klog/v2"
)

const libraryProblem = "A connection or service problem."

// Configure global library loggers once, before command or server workers start.
// Kubernetes runtime.HandleError uses klog, so its handler and backoff stay intact.
func (a application) libraryDiagnostics(ctx context.Context, serve bool) (*libraryDiagnostics, context.Context) {
	d := &libraryDiagnostics{app: a, serve: serve}
	logger := slog.New(libraryHandler{diagnostics: d})
	slog.SetDefault(logger)
	log.SetOutput(d)
	log.SetFlags(0)
	klog.SetLoggerWithOptions(logr.FromSlogHandler(logger.Handler()), klog.ContextualLogger(true), klog.WriteKlogBuffer(d.klogBuffer))
	otel.SetLogger(logr.FromSlogHandler(logger.Handler()))
	concurrent.ErrorLogger.SetOutput(d)
	logrus.SetOutput(io.Discard)
	logrus.SetLevel(logrus.WarnLevel)
	logrus.AddHook(libraryHook{diagnostics: d})
	grpclog.SetLoggerV2(grpclog.NewLoggerV2(io.Discard, d, io.Discard))
	return d, logging.WithLogger(ctx, logging.NewSlogLoggerCustom(logging.Error, logging.Text, d))
}

type libraryDiagnostics struct {
	mu    sync.Mutex
	app   application
	serve bool
	seen  bool
}

func (d *libraryDiagnostics) record() {
	if d.serve {
		slog.New(slog.NewTextHandler(d.app.diagnostic, nil)).Warn(libraryProblem)
		return
	}
	d.mu.Lock()
	d.seen = true
	d.mu.Unlock()
}

func (d *libraryDiagnostics) Write(body []byte) (int, error) {
	// Unstructured records carry no severity metadata. Keep nonempty records.
	if len(bytes.TrimSpace(body)) != 0 {
		d.record()
	}
	return len(body), nil
}

// The formatted klog API otherwise maps warnings and fatal records to Info.
func (d *libraryDiagnostics) klogBuffer(body []byte) {
	if len(body) == 0 || body[0] == 'I' {
		return
	}
	if body[0] == 'F' {
		d.fatal()
		return
	}
	d.record()
}

func (d *libraryDiagnostics) fatal() {
	d.record()
	if !d.serve {
		_ = writeWrapped(d.app.diagnostic, libraryProblem)
	}
}

// The returned process code is authoritative; records only add context.
func (d *libraryDiagnostics) finish(code int) int {
	klog.Flush()
	if d.serve || code == 0 {
		return code
	}
	d.mu.Lock()
	seen := d.seen
	d.mu.Unlock()
	if seen {
		_ = writeWrapped(d.app.diagnostic, "Also seen: "+libraryProblem)
	}
	return code
}
