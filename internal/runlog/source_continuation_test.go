package runlog

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestArchivedSourceContinuesOnlyAtRetainedSpanBoundary(t *testing.T) {
	for _, prefix := range []string{"retained-part", strings.Repeat("x", maxRecordBytes), strings.Repeat("x", maxRecordBytes+1), strings.Repeat("x", maxRecordBytes+1) + "\nshort"} {
		t.Run(fmt.Sprintf("%d-bytes", len(prefix)), func(t *testing.T) { checkArchivedContinuation(t, prefix) })
	}
}

func checkArchivedContinuation(t *testing.T, prefix string) {
	t.Helper()
	s := newStore(t, 1<<20)
	entry := native("one")
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Sequence: 1, Source: io.NopCloser(strings.NewReader(prefix)), Banner: "##### Oberth assist cycle\n"}); err != nil {
		t.Fatal(err)
	}
	capture(t, s, entry, prefix+" completion\nnext\n")
	want := " completion\nnext\n"
	if len(prefix) == maxRecordBytes+1 {
		want = "next\n"
	}
	for _, test := range []struct {
		offset int64
		want   string
	}{
		{int64(len(prefix)), want},
		{int64(len(prefix) + 1), "next\n"},
	} {
		source, err := s.OpenSource(t.Context(), "run", entry)
		if err != nil {
			t.Fatal(err)
		}
		body, _, err := ReadSource(t.Context(), source, Filter{ByteOffset: &test.offset}, true)
		_ = source.Close()
		if err != nil || string(body) != test.want {
			t.Fatalf("offset=%d body=%q want=%q err=%v", test.offset, body, test.want, err)
		}
	}
}
