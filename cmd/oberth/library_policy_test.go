package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"testing"
	"weak"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestLibraryRecordsFollowOnlyProcessOutcome(t *testing.T) {
	for _, code := range []int{0, 1, 2, 130} {
		var diagnostic bytes.Buffer
		d := libraryDiagnostics{app: application{diagnostic: &diagnostic}}
		d.record()
		d.record()
		if diagnostic.Len() != 0 {
			t.Fatal("record was printed before the process outcome", diagnostic.String())
		}
		want := 0
		if code != 0 {
			want = 1
		}
		if got := d.finish(code); got != code || strings.Count(diagnostic.String(), "Also seen: ") != want {
			t.Fatal("record changed process outcome or context count", got, code, diagnostic.String())
		}
	}
}

func TestLibraryProblemMessageIsConstantAndBounded(t *testing.T) {
	if libraryProblem != "A connection or service problem." || publicerr.CheckMessage(libraryProblem, 40) != nil {
		t.Fatal("library context changed or exceeded its bound", libraryProblem)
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

type privateLibraryPath struct{ payload string }

func (privateLibraryPath) Error() string { return "private-token in dependency failure" }
func (privateLibraryPath) Path() string  { return strings.Repeat("private-token", 64) }

func TestLibraryRecordsReleasePrivateCauses(t *testing.T) {
	d := &libraryDiagnostics{app: application{diagnostic: io.Discard}}
	private := func() weak.Pointer[privateLibraryPath] {
		cause := &privateLibraryPath{payload: strings.Repeat("private-token", 1024)}
		h := libraryHandler{diagnostics: d}
		logger := h.WithAttrs([]slog.Attr{slog.Any("err", cause)})
		record := slog.Record{Level: slog.LevelError, Message: "private-token"}
		record.AddAttrs(slog.Any("err", cause))
		if err := logger.Handle(t.Context(), record); err != nil {
			t.Fatal(err)
		}
		return weak.Make(cause)
	}()
	runtime.GC()
	if private.Value() != nil {
		t.Fatal("library diagnostics retained a raw cause after its record")
	}
	runtime.KeepAlive(d)
}

func TestLibraryWarningAddsContextToUnrelatedFailure(t *testing.T) {
	var diagnostic bytes.Buffer
	d := libraryDiagnostics{app: application{diagnostic: &diagnostic}}
	d.klogBuffer([]byte("W1130 benign deprecation notice"))
	code := d.app.failed(errors.New("release not found"))
	if d.finish(code) != code || !strings.HasSuffix(diagnostic.String(), "Also seen: A connection or service problem.\n") || strings.Contains(diagnostic.String(), "Cause:") {
		t.Fatal("library warning claimed to cause an unrelated failure", diagnostic.String())
	}
}

func TestLibraryInterruptKeepsOnlyContext(t *testing.T) {
	var diagnostic bytes.Buffer
	d := libraryDiagnostics{app: application{diagnostic: &diagnostic}}
	_, err := d.Write([]byte("error copying from local connection to remote stream: connection reset by peer"))
	if err != nil || d.finish(130) != 130 || diagnostic.String() != "Also seen: A connection or service problem.\n" {
		t.Fatal("teardown context replaced the interrupt outcome", diagnostic.String(), err)
	}
}

func TestLibraryFailureKeepsMetadataPrivate(t *testing.T) {
	for _, serve := range []bool{false, true} {
		var diagnostic bytes.Buffer
		d := libraryDiagnostics{app: application{diagnostic: &diagnostic}, serve: serve}
		h := libraryHandler{diagnostics: &d}
		r := slog.Record{Level: slog.LevelError, Message: "private-token dependency failed"}
		r.AddAttrs(slog.Any("err", privateLibraryPath{}))
		if err := h.WithAttrs([]slog.Attr{slog.Any("err", privateLibraryPath{})}).Handle(t.Context(), r); err != nil {
			t.Fatal(err)
		}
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
		d.record()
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
