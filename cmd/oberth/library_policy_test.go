package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestLibraryRecordsFollowOnlyProcessOutcome(t *testing.T) {
	for _, cause := range []error{syscall.ECONNRESET, syscall.EPIPE, net.ErrClosed, io.EOF, io.ErrUnexpectedEOF, context.DeadlineExceeded, errors.New("private-token")} {
		for _, code := range []int{0, 1, 2, 130} {
			var diagnostic bytes.Buffer
			d := libraryDiagnostics{app: application{diagnostic: &diagnostic}}
			d.record(cause, "recorded before the outcome")
			d.record(errors.New("later record"), "second record")
			if diagnostic.Len() != 0 {
				t.Fatal("record was printed before the process outcome", diagnostic.String())
			}
			want := 0
			if code != 0 {
				want = 1
			}
			if !errors.Is(d.first, cause) {
				t.Fatal("first cause was replaced", d.first)
			}
			if got := d.finish(code); got != code || strings.Count(diagnostic.String(), "Cause: ") != want {
				t.Fatal("record changed process outcome or cause count", got, code, diagnostic.String())
			}
		}
	}
}

func TestLibraryFailurePreservesPrivateCauseAndMessageBounds(t *testing.T) {
	for _, cause := range []error{syscall.ECONNRESET, syscall.EPIPE, io.ErrUnexpectedEOF, context.DeadlineExceeded, syscall.EACCES, errors.New("TLS certificate refused"), errors.New("private-token")} {
		err := libraryFailure(cause, "stream failed")
		var refusal *publicerr.Error
		if !errors.As(err, &refusal) || !errors.Is(err, cause) {
			t.Fatal("library failure lost its original cause", err)
		}
		if refusal.Reason() != "A connection or service failed." || refusal.Remedy() != "Check the connection and access settings." {
			t.Fatal("unexpected public diagnostic for a library record", refusal)
		}
		if publicerr.CheckMessage(refusal.Reason(), 40) != nil || publicerr.CheckMessage(refusal.Remedy(), 120) != nil {
			t.Fatal("library refusal exceeded message bounds", refusal)
		}
		if strings.Contains(err.Error(), "private-token") {
			t.Fatal("private cause became a public diagnostic", err)
		}
	}
	err := libraryFailure(nil, "private-token from an unstructured logger")
	if errors.Unwrap(err).Error() != "private-token from an unstructured logger" || strings.Contains(err.Error(), "private-token") {
		t.Fatal("unstructured logger cause was lost or exposed", err)
	}
}

func TestLibraryBlankWritesDoNotInventFailure(t *testing.T) {
	var diagnostic bytes.Buffer
	d := libraryDiagnostics{app: application{diagnostic: &diagnostic}}
	for _, body := range [][]byte{nil, {}, []byte("\n\t ")} {
		if n, err := d.Write(body); n != len(body) || err != nil {
			t.Fatal("blank log write failed", n, err)
		}
	}
	if d.finish(0) != 0 || diagnostic.Len() != 0 {
		t.Fatal("blank library output invented a failure", diagnostic.String())
	}
}

type privateLibraryPath struct{}

func (privateLibraryPath) Error() string { return "private-token in dependency failure" }
func (privateLibraryPath) Path() string  { return strings.Repeat("private-token", 64) }

func TestLibraryFailureKeepsMetadataPrivate(t *testing.T) {
	for _, serve := range []bool{false, true} {
		var diagnostic bytes.Buffer
		d := libraryDiagnostics{app: application{diagnostic: &diagnostic}, serve: serve}
		d.record(privateLibraryPath{}, "dependency failed")
		if d.finish(1) != 1 || strings.Contains(diagnostic.String(), "private-token") {
			t.Fatal("library diagnostic exposed error metadata", diagnostic.String())
		}
	}
}

func TestLibraryDiagnosticWritesReleaseStateLock(t *testing.T) {
	for _, serve := range []bool{false, true} {
		d := libraryDiagnostics{serve: serve}
		writer := &libraryLockWriter{mu: &d.mu}
		d.app.diagnostic = writer
		d.record(io.ErrUnexpectedEOF, "private-token")
		if d.finish(1) != 1 || writer.locked || writer.body.Len() == 0 {
			t.Fatal("diagnostic write held the state mutex or lost the record", serve, writer.locked, writer.body.String())
		}
	}
}

type libraryLockWriter struct {
	mu     *sync.Mutex
	body   bytes.Buffer
	locked bool
}

func (w *libraryLockWriter) Write(body []byte) (int, error) {
	if w.mu.TryLock() {
		w.mu.Unlock()
	} else {
		w.locked = true
	}
	return w.body.Write(body)
}
