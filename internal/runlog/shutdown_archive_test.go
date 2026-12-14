package runlog

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type shutdownArchiveSource struct {
	io.Reader
	io.Closer
}

func TestShutdownArchiveRetainsCommittedBytesAndReplaysSource(t *testing.T) {
	directory := t.TempDir()
	s, err := Open(t.Context(), directory, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err = s.Append(t.Context(), "run", []byte("committed\n")); err != nil {
		t.Fatal(err)
	}
	entry := native("one")
	pause := &pausedSource{started: make(chan struct{}), closed: make(chan struct{})}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	request := SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) {
		return shutdownArchiveSource{Reader: io.MultiReader(strings.NewReader("unpublished\n"), pause), Closer: pause}, nil
	}}
	done := make(chan error, 1)
	go func() { done <- Archive(ctx, s, request) }()
	<-pause.started
	stop()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("archive lost shutdown cause", err)
	}
	if ready, err := s.Archived(t.Context(), "run", []ContainerLog{entry}); err != nil || ready {
		t.Fatal("cancelled archive permits source cleanup", ready, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(t.Context(), directory, 4096)
	if err != nil {
		t.Fatal(err)
	}
	assertShutdownArchiveReplay(t, s, request)
}

func assertShutdownArchiveReplay(t *testing.T, s *Store, request SourceCapture) {
	t.Helper()
	request.Open = func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("complete\n")), nil
	}
	if err := Archive(t.Context(), s, request); err != nil {
		t.Fatal(err)
	}
	body, _, err := s.Read(t.Context(), "run", ReadRequest{})
	if err != nil || string(body) != "committed\ncomplete\n" {
		t.Fatal("shutdown lost committed bytes or duplicated an unfinished copy", string(body), err)
	}
	if ready, err := s.Archived(t.Context(), "run", []ContainerLog{request.Container}); err != nil || !ready {
		t.Fatal("replayed archive is not durable", ready, err)
	}
}
