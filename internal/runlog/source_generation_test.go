package runlog

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestCapturedCursorDoesNotReplaceFollowingSource(t *testing.T) {
	for _, liveFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(liveFirst), func(t *testing.T) {
			s := newStore(t, 64<<10)
			live, closed := native("live"), native("closed")
			entries := []ContainerLog{closed, live}
			if liveFirst {
				entries = []ContainerLog{live, closed}
			}
			if err := s.Track(t.Context(), "run", entries); err != nil {
				t.Fatal(err)
			}
			capture(t, s, closed, "archived\n")
			if err := s.Assist(t.Context(), "run", live, AssistCapture{Sequence: 1, Banner: "resuming step\n", Source: io.NopCloser(strings.NewReader("live\n"))}); err != nil {
				t.Fatal(err)
			}
			_, meta, err := s.Read(t.Context(), "run", ReadRequest{})
			if err != nil || !meta.Follow || meta.FollowSkipBytes != 5 || meta.FollowGeneration != 0 {
				t.Fatal("finished sibling replaced the live source cursor", meta, err)
			}
		})
	}
}

func TestArchivedRotationKeepsSourceCursor(t *testing.T) {
	s := newStore(t, 64<<10)
	entry := native("held")
	for i, source := range []string{"old failed log\n", "new\n"} {
		input := AssistCapture{Sequence: int64(i + 1), Banner: fmt.Sprintf("##### Oberth assist cycle %d\nresuming step\n", i+1), Source: io.NopCloser(strings.NewReader(source))}
		if err := s.Assist(t.Context(), "run", entry, input); err != nil {
			t.Fatal(err)
		}
	}
	const source = "new\ncycle 2 output\n"
	if err := Archive(t.Context(), s, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(source)), nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), s.directory, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, request := range []ReadRequest{
		{Selector: Selector{Step: "build"}},
		{Selector: Selector{Step: "build"}, Filter: Filter{Tail: true, Limit: 1}},
		{Selector: Selector{NodeID: entry.NodeID, Container: entry.Container}},
		{Selector: Selector{NodeID: entry.NodeID, Container: entry.Container}, Filter: Filter{Tail: true, Limit: 1}},
	} {
		body, meta, err := s.Read(t.Context(), "run", request)
		if err != nil || meta.Follow || meta.FollowGeneration != 1 || meta.FollowSkipBytes != int64(len(source)) || !strings.HasSuffix(string(body), "cycle 2 output\n") {
			t.Fatalf("archived rotation lost its source cursor: %q %+v: %v", body, meta, err)
		}
	}
}

func TestAssistFollowGenerationSurvivesRotationAndReopen(t *testing.T) {
	s := newStore(t, 64<<10)
	entry := native("held")
	entry.State = Following
	source, want := "", ""
	for i, sample := range []struct {
		source     string
		generation int64
	}{
		{"old failed log\n", 0},
		{"old failed log\nmore\n", 0},
		{"new\n", 1},
		{"new\n", 1},
		{"new\nmore lines\n", 1},
		{"equal new size\n", 2},
		{"", 2}, // An unavailable capture retains the same native cursor.
		{"next\n", 3},
	} {
		sequence := int64(i + 1)
		banner := fmt.Sprintf("##### Oberth assist cycle %d\nresuming step\n", sequence)
		input := AssistCapture{Sequence: sequence, Banner: banner}
		if sample.source == "" {
			input.Gap.Detail = "native logs unavailable"
			banner += "checkpoint output unavailable\n"
		} else {
			input.Source = io.NopCloser(strings.NewReader(sample.source))
			if !strings.HasPrefix(sample.source, source) {
				want += sourceRotatedDetail + "\n"
				source = ""
			}
			want += strings.TrimPrefix(sample.source, source)
			source = sample.source
		}
		if err := s.Assist(t.Context(), "run", entry, input); err != nil {
			t.Fatal(err)
		}
		want += banner
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(t.Context(), s.directory, 64<<10)
		if err != nil {
			t.Fatal(err)
		}
		s = reopened
		t.Cleanup(func() { _ = reopened.Close() })
		if err := s.Track(t.Context(), "run", []ContainerLog{entry}); err != nil {
			t.Fatal(err)
		}
		cursor := entry
		cursor.SourceGeneration, cursor.SourceBytes = sample.generation, int64(len(source))
		checkFollowCursor(t, s, want, cursor)
	}
}

func checkFollowCursor(t *testing.T, s *Store, want string, cursor ContainerLog) {
	t.Helper()
	for _, selector := range []Selector{{Step: "build"}, {NodeID: cursor.NodeID, Container: cursor.Container}} {
		body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: selector, Filter: Filter{Limit: 100}})
		if err != nil || string(body) != want || !meta.Follow || meta.FollowGeneration != cursor.SourceGeneration || meta.FollowSkipBytes != cursor.SourceBytes {
			t.Fatalf("source cursor lost its rotation generation: %q %+v; want %+v: %v", body, meta, cursor, err)
		}
		_, tail, err := s.Read(t.Context(), "run", ReadRequest{Selector: selector, Filter: Filter{Tail: true, Limit: 1}})
		if err != nil || tail.FollowGeneration != meta.FollowGeneration || tail.FollowSkipBytes != meta.FollowSkipBytes {
			t.Fatal("tail window changed the source cursor", tail, err)
		}
	}
}
