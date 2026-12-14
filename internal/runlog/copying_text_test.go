package runlog

import (
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestActiveCopyDoesNotAdviseRerun(t *testing.T) {
	for _, tc := range []struct {
		name               string
		earlier, following bool
	}{
		{"empty", false, false},
		{"earlier", true, false},
		{"following", false, true},
		{"earlier-following", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) { checkActiveCopyText(t, tc.earlier, tc.following) })
	}
}

func checkActiveCopyText(t *testing.T, earlier, following bool) {
	t.Helper()
	s := newStore(t, 4096)
	want := ""
	if earlier {
		want = "earlier output\n"
		capture(t, s, native("old"), want)
	}
	entry := native("next")
	if following {
		entry.State = Following
	}
	reservation, err := s.Reserve(t.Context(), "run", entry)
	if err != nil {
		t.Fatal(err)
	}
	source, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- reservation.Capture(t.Context(), CaptureRequest{Source: source})
		close(done)
	}()
	t.Cleanup(func() { _ = source.Close(); _ = writer.Close(); <-done })
	if _, err = io.WriteString(writer, "arriving output\n"); err != nil {
		t.Fatal(err)
	}
	assertActiveCopyReceipt(t, s)
	for _, selector := range []Selector{{}, {Step: "build"}, {NodeID: "next", Container: "main"}} {
		selectedBody := want
		if selector.NodeID != "" {
			selectedBody = ""
		}
		for _, tail := range []bool{false, true} {
			assertCopyingSnapshot(t, s, ReadRequest{Selector: selector, Filter: Filter{Tail: tail}}, selectedBody)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	assertCompletedCopyText(t, s, want+"arriving output\n")
}

func assertActiveCopyReceipt(t *testing.T, s *Store) {
	t.Helper()
	entries, err := s.Containers(t.Context(), "run")
	if err != nil || len(entries) == 0 {
		t.Fatal(entries, err)
	}
	entry := entries[len(entries)-1]
	if entry.State != Copying || entry.Reason != "" || entry.Detail != "" {
		t.Fatal("active receipt reported an incomplete capture", entry)
	}
}

func assertCopyingSnapshot(t *testing.T, s *Store, request ReadRequest, want string) {
	t.Helper()
	body, meta, err := s.Read(t.Context(), "run", request)
	assertCopyingMeta(t, meta)
	if request.Selector != (Selector{}) && want == "" {
		if publicerr.Classify(err).Reason() != copyingReason {
			t.Fatal("empty selection lost its copying explanation", meta, err)
		}
	} else if err != nil || string(body) != want {
		t.Fatal("copy exposed uncommitted bytes or lost earlier output", string(body), meta, err)
	}
}

func assertCopyingMeta(t *testing.T, meta Meta) {
	t.Helper()
	if !meta.Copying || meta.Follow || meta.Truncated || meta.Detail != "" || meta.Reason == pendingReason {
		t.Fatal("active read reported an incomplete capture", meta)
	}
}

func assertCompletedCopyText(t *testing.T, s *Store, want string) {
	t.Helper()
	body, meta, err := s.Read(t.Context(), "run", ReadRequest{})
	if err != nil || string(body) != want || meta.Copying || meta.Follow || meta.Truncated || meta.Reason != "" || meta.Detail != "" {
		t.Fatal("completed copy did not become available", string(body), meta, err)
	}
}
