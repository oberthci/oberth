package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"strings"
	"sync"
	"syscall"

	"github.com/argoproj/argo-workflows/v4/util/logging"
	restfullog "github.com/emicklei/go-restful/v3/log"
	"github.com/go-logr/logr"
	"github.com/go-sql-driver/mysql"
	"github.com/modern-go/concurrent"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc/grpclog"
	"k8s.io/klog/v2"
)

// Configure global library loggers once, before command or server workers start.
// Kubernetes runtime.HandleError uses klog, so its handler and backoff stay intact.
func (a application) libraryDiagnostics(ctx context.Context) (*libraryDiagnostics, context.Context) {
	d := &libraryDiagnostics{app: a}
	logger := slog.New(libraryHandler{diagnostics: d})
	slog.SetDefault(logger)
	log.SetOutput(d)
	log.SetFlags(0)
	klog.SetLoggerWithOptions(logr.FromSlogHandler(logger.Handler()), klog.ContextualLogger(true), klog.WriteKlogBuffer(d.klogBuffer))
	otel.SetLogger(logr.FromSlogHandler(logger.Handler()))
	concurrent.ErrorLogger.SetOutput(d)
	restfullog.SetLogger(log.New(d, "", 0))
	if err := mysql.SetLogger(log.New(d, "", 0)); err != nil {
		d.record(err, "", true)
	}
	logrus.SetOutput(io.Discard)
	logrus.SetLevel(logrus.WarnLevel)
	logrus.AddHook(libraryHook{diagnostics: d})
	grpclog.SetLoggerV2(grpclog.NewLoggerV2(io.Discard, d, d))
	return d, logging.WithLogger(ctx, logging.NewSlogLoggerCustom(logging.Error, logging.Text, d))
}

type libraryDiagnostics struct {
	mu       sync.Mutex
	app      application
	closing  *publicerr.Error
	reported bool
}

func (d *libraryDiagnostics) record(err error, message string, fatal bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !fatal && libraryStreamClose(err, message) {
		if d.closing == nil {
			d.closing = libraryFailure(err, message)
		}
		return
	}
	if !d.reported {
		d.reported = true
		d.report(libraryFailure(err, message))
	}
}

func (d *libraryDiagnostics) Write(body []byte) (int, error) {
	// Writers have no severity metadata: even log.Fatal must report before exit.
	if message := strings.TrimSpace(string(body)); message != "" {
		d.record(nil, message, true)
	}
	return len(body), nil
}

// The formatted klog API otherwise maps warnings and fatal records to Info.
func (d *libraryDiagnostics) klogBuffer(body []byte) {
	if len(body) == 0 || body[0] == 'I' {
		return
	}
	message := strings.TrimSpace(string(body))
	if _, text, ok := strings.Cut(message, "] "); ok {
		message = text
	}
	d.record(nil, message, body[0] == 'F')
}

func (d *libraryDiagnostics) finish(code int) int {
	klog.Flush()
	d.mu.Lock()
	defer d.mu.Unlock()
	if code == 0 && d.reported {
		code = 1
	}
	if code != 0 && d.closing != nil {
		d.reported = true
		d.report(d.closing)
	}
	return code
}

func (d *libraryDiagnostics) report(failure *publicerr.Error) {
	// A dependency's Path or Detail interface is not public command metadata.
	_ = d.app.writeRefusal(refusalMessage{Reason: failure.Reason(), Remedy: failure.Remedy()}, false)
}

// Only native stream-copy closure diagnostics can wait for a successful result.
// A live EOF, timeout or unrelated reset is still a failure.
func libraryStreamClose(err error, message string) bool {
	if err != nil {
		message = err.Error()
	}
	copying := strings.HasPrefix(message, "error copying from local connection to remote stream: ") ||
		strings.HasPrefix(message, "error copying from remote stream to local connection: ")
	return copying && (strings.HasSuffix(message, ": connection reset by peer") ||
		strings.HasSuffix(message, ": broken pipe") || strings.HasSuffix(message, ": use of closed network connection"))
}

// Library records can contain credentials and payloads. Publish a cause category,
// retaining the original error privately, through the ordinary refusal renderer.
func libraryFailure(err error, message string) *publicerr.Error {
	if err != nil {
		message = err.Error()
	} else {
		err = errors.New(message)
	}
	reason := "Library operation failed."
	switch {
	case errors.Is(err, syscall.ECONNRESET) || strings.Contains(message, "connection reset by peer"):
		reason = "Library connection was reset."
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), strings.Contains(message, "EOF"):
		reason = "Library stream ended early."
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(message, "timeout"), strings.Contains(message, "deadline exceeded"):
		reason = "Library request timed out."
	case errors.Is(err, syscall.EPIPE), strings.Contains(message, "broken pipe"), strings.Contains(message, "closed network connection"):
		reason = "Library stream was closed."
	case strings.Contains(message, "certificate"), strings.Contains(message, "TLS"):
		reason = "Library TLS verification failed."
	case errors.Is(err, syscall.EACCES), strings.Contains(message, "permission denied"), strings.Contains(message, "Forbidden"):
		reason = "Library access was refused."
	}
	return publicerr.New(publicerr.Unavailable, reason, "Check the connection and access settings, then retry the command.", err)
}
