package runlog

import (
	"io"
	"strings"
	"testing"
)

type pausedRefreshSource struct {
	io.Reader
	started, proceed chan struct{}
}

func (s *pausedRefreshSource) Read(p []byte) (int, error) {
	if s.started != nil {
		close(s.started)
		s.started = nil
		<-s.proceed
	}
	return s.Reader.Read(p)
}
func (s *pausedRefreshSource) Close() error { return nil }
func TestConcurrentAssistRefreshKeepsNewerSnapshot(t *testing.T) {
	s := newStore(t, 65536)
	entry := native("held")
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("original\n")), Sequence: 1, Banner: "resuming\n"}); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Containers(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	entry = entries[0]
	started, proceed := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.Assist(t.Context(), "run", entry, AssistCapture{Source: &pausedRefreshSource{Reader: strings.NewReader("original\nfirst\n"), started: started, proceed: proceed}, Sequence: 1, Refresh: true})
	}()
	<-started
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("original\nfirst\nsecond\n")), Sequence: 1, Refresh: true}); err != nil {
		t.Fatal(err)
	}
	close(proceed)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	body, _, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{Step: "build"}, Filter: Filter{Limit: 100}})
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "original\nresuming\nfirst\nsecond\n" {
		t.Fatalf("concurrent snapshots duplicated retained output: %q", body)
	}
}
