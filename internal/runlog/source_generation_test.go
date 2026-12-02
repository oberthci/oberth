package runlog

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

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
