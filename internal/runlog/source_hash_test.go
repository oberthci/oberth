package runlog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

func TestCaptureHashesOutsideGate(t *testing.T) {
	for _, limited := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "concurrent-cap"}[limited], func(t *testing.T) {
			checkCaptureHashesOutsideGate(t, limited)
		})
	}
}

func checkCaptureHashesOutsideGate(t *testing.T, limited bool) {
	t.Helper()
	s := newStore(t, 1024)
	entry := native("held")
	prefix, banner := "original error\n", "##### Oberth assist cycle 1\nresuming step\n"
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(prefix)), Sequence: 1, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.archiveFault = func(point string) error {
		if point == "capture.hash" {
			calls++
			if len(s.gate) != 0 {
				t.Error("source hashing held the store gate")
			}
		}
		return nil
	}
	source := prefix + strings.Repeat("rerun output\n", 40)
	reader := &appendDuringRead{Reader: strings.NewReader(source)}
	other := ""
	if limited {
		other = strings.Repeat("other output\n", 60)
		reader.append = func() error { return s.Append(t.Context(), "run", []byte(other)) }
	}
	if err := Archive(t.Context(), s, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) { return reader, nil }}); err != nil {
		t.Fatal(err)
	}
	checkCaptureHashResult(t, s, source, hashCaptureResult{written: prefix + banner + other, calls: calls})
}

type appendDuringRead struct {
	*strings.Reader
	append func() error
}

func (r *appendDuringRead) Read(p []byte) (int, error) {
	if r.append != nil {
		appendOutput := r.append
		r.append = nil
		if err := appendOutput(); err != nil {
			return 0, err
		}
	}
	return r.Reader.Read(p)
}
func (*appendDuringRead) Close() error { return nil }

type hashCaptureResult struct {
	written string
	calls   int
}

func checkCaptureHashResult(t *testing.T, s *Store, source string, result hashCaptureResult) {
	t.Helper()
	written, calls := result.written, result.calls
	kept := min(len(source), len("original error\n")+1024-len(written))
	digest := sha256.Sum256([]byte(source[:kept]))
	entries, err := s.Containers(t.Context(), "run")
	if err != nil || len(entries) != 1 || entries[0].SourceBytes != int64(kept) || entries[0].SourceSHA256 != hex.EncodeToString(digest[:]) {
		t.Fatal("retained source cursor or digest changed", entries, kept, err)
	}
	wantCalls := 1
	if kept < len(source) {
		wantCalls++
	}
	if calls != wantCalls {
		t.Fatal("source hashes were not prepared in the spool pass", calls, wantCalls)
	}
	body, _, err := s.Read(t.Context(), "run", ReadRequest{Filter: Filter{Limit: 200}})
	want := written + source[len("original error\n"):kept]
	if err != nil || string(body) != want {
		t.Fatalf("capture changed native output: %v\n%s\nwant:\n%s", err, body, want)
	}
}

func TestAssistHashesConcurrentCursorOutsideGate(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	prefix, middle, tail := "original error\n", "first rerun\n", "second rerun\n"
	banner := "##### Oberth assist cycle\nresuming step\n"
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(prefix)), Sequence: 1, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.archiveFault = func(point string) error {
		if point == "capture.hash" {
			calls++
			if len(s.gate) != 0 {
				t.Error("concurrent cursor hashing held the store gate")
			}
		}
		return nil
	}
	source := &appendDuringRead{Reader: strings.NewReader(prefix + middle + tail), append: func() error {
		return s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(prefix + middle)), Sequence: 2, Banner: banner})
	}}
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: source, Sequence: 3, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	body, _, err := s.Read(t.Context(), "run", ReadRequest{Filter: Filter{Limit: 100}})
	want := prefix + banner + middle + banner + tail + banner
	if err != nil || string(body) != want || calls != 3 {
		t.Fatal("concurrent cursor duplicated or lost source bytes", string(body), calls, err)
	}
}
