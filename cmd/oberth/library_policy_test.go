package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestLibraryClosureRequiresSuccessfulOperation(t *testing.T) {
	for _, cause := range []error{syscall.ECONNRESET, syscall.EPIPE, net.ErrClosed} {
		for _, direction := range []string{"local connection to remote stream", "remote stream to local connection"} {
			for _, code := range []int{0, 1, 130} {
				var diagnostic bytes.Buffer
				d := libraryDiagnostics{app: application{diagnostic: &diagnostic}}
				err := fmt.Errorf("error copying from %s: %w", direction, cause)
				d.record(err, "Unhandled Error", false)
				if diagnostic.Len() != 0 {
					t.Fatal("teardown was reported before the result", cause, diagnostic.String())
				}
				if got := d.finish(code); got != code || (diagnostic.Len() == 0) != (code == 0) {
					t.Fatal("teardown ignored the operation result", cause, got, code, diagnostic.String())
				}
			}
		}
	}
	for _, cause := range []error{io.EOF, io.ErrUnexpectedEOF, context.DeadlineExceeded, errors.New("connection reset by peer while reading")} {
		if libraryStreamClose(fmt.Errorf("error copying from local connection to remote stream: %w", cause), "Unhandled Error") {
			t.Fatal("live failure was classified as teardown", cause)
		}
	}
	if libraryStreamClose(syscall.ECONNRESET, "live request") {
		t.Fatal("unrelated connection reset was classified as stream teardown")
	}
}

func TestLibraryFailurePreservesPrivateCauseAndMessageBounds(t *testing.T) {
	for _, cause := range []error{syscall.ECONNRESET, syscall.EPIPE, io.ErrUnexpectedEOF, context.DeadlineExceeded, syscall.EACCES, errors.New("TLS certificate refused"), errors.New("private-token")} {
		err := libraryFailure(cause, "stream failed")
		var refusal *publicerr.Error
		if !errors.As(err, &refusal) || !errors.Is(err, cause) {
			t.Fatal("library failure lost its original cause", err)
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
	var diagnostic bytes.Buffer
	d := libraryDiagnostics{app: application{diagnostic: &diagnostic}}
	d.record(privateLibraryPath{}, "dependency failed", false)
	if d.finish(0) != 1 || strings.Contains(diagnostic.String(), "private-token") {
		t.Fatal("library diagnostic exposed error metadata", diagnostic.String())
	}
}
