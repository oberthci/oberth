package runlog

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestAssistRefreshKeepsFailedAttemptsAndBound(t *testing.T) {
	for _, bound := range []int64{128, 65536} {
		s := newStore(t, bound)
		entry := native("held")
		source, want := "original error\n", "original error\n"
		for cycle := int64(1); cycle <= 3; cycle++ {
			banner := fmt.Sprintf("##### Oberth assist cycle %d #####\nresuming step\n", cycle)
			if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(source)), Sequence: cycle, Banner: banner}); err != nil {
				t.Fatal(err)
			}
			want += banner
			output := fmt.Sprintf("attempt %d setup failed\n", cycle)
			source += output
			want += output
			for range 2 {
				entry = currentAssistEntry(t, s)
				if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(source)), Sequence: cycle, Refresh: true}); err != nil {
					t.Fatal(err)
				}
			}
			body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{Step: "build"}, Filter: Filter{Limit: 100}})
			if err != nil || len(body) > int(bound) || bound == 65536 && string(body) != want {
				t.Fatal("attempt missing, duplicated or unbounded", string(body), meta, err)
			}
		}
	}
}

func currentAssistEntry(t *testing.T, s *Store) ContainerLog {
	t.Helper()
	entries, err := s.Containers(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	return entries[0]
}
