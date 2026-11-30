package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"strings"
	"sync"

	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/go-logr/logr"
	"github.com/modern-go/concurrent"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc/grpclog"
	"k8s.io/klog/v2"
)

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
	grpclog.SetLoggerV2(grpclog.NewLoggerV2(io.Discard, d, d))
	return d, logging.WithLogger(ctx, logging.NewSlogLoggerCustom(logging.Error, logging.Text, d))
}

type libraryDiagnostics struct {
	mu    sync.Mutex
	app   application
	serve bool
	first *publicerr.Error
}

func (d *libraryDiagnostics) record(err error, message string) {
	if d.serve {
		d.report(libraryFailure(err, message))
		return
	}
	d.mu.Lock()
	if d.first == nil {
		d.first = libraryFailure(err, message)
	}
	d.mu.Unlock()
}

func (d *libraryDiagnostics) Write(body []byte) (int, error) {
	// Unstructured records carry no severity metadata. Keep nonempty records.
	if message := strings.TrimSpace(string(body)); message != "" {
		d.record(nil, message)
	}
	return len(body), nil
}

// The formatted klog API otherwise maps warnings and fatal records to Info.
func (d *libraryDiagnostics) klogBuffer(body []byte) {
	if len(body) == 0 || body[0] == 'I' {
		return
	}
	d.record(nil, string(body))
}

// The returned process code is authoritative; records only explain a failure.
func (d *libraryDiagnostics) finish(code int) int {
	klog.Flush()
	if d.serve || code == 0 {
		return code
	}
	d.mu.Lock()
	first := d.first
	d.mu.Unlock()
	if first != nil {
		_ = writeWrapped(d.app.diagnostic, "Cause: "+first.Reason())
	}
	return code
}

func (d *libraryDiagnostics) report(failure *publicerr.Error) {
	// Format privately, then write the complete bounded record outside any state
	// lock. Dependency Path/Detail metadata never enters the public renderer.
	var body bytes.Buffer
	app := d.app
	app.diagnostic = &body
	_ = app.writeRefusal(refusalMessage{Reason: failure.Reason(), Remedy: failure.Remedy()}, false)
	_, _ = d.app.diagnostic.Write(body.Bytes())
}

// Raw records and attributes remain private, regardless of logger or wording.
func libraryFailure(err error, message string) *publicerr.Error {
	if err == nil {
		err = errors.New(message)
	}
	return publicerr.New(publicerr.Unavailable, "A connection or service failed.", "Check the connection and access settings.", err)
}
