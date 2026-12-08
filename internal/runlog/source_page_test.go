package runlog

import (
	"io"
	"strings"
	"testing"
)

func TestSourcePagesCarryCursorAcrossMatchesAndFragments(t *testing.T) {
	filter := Filter{ByteOffset: new(int64(0)), Limit: 1, Pattern: "marker"}
	source := "marker same\nignored\nmarker same\npartial"
	var output strings.Builder
	for range 3 {
		body, meta, err := ReadSource(t.Context(), strings.NewReader(source), filter, false)
		if err != nil || meta.NextByteOffset != 0 || !meta.LivePreview || meta.ScannedBytes > MaxScanBytes {
			t.Fatal(meta, err)
		}
		output.Write(body)
		filter.ByteOffset = new(meta.SourceOffset)
	}
	if output.String() != "marker same\nmarker same\n" || *filter.ByteOffset != int64(strings.Index(source, "partial")) {
		t.Fatal("source cursor lost matches or replayed a page", output.String(), *filter.ByteOffset)
	}
}

func TestSourcePageCompletesPartialAndFinalLines(t *testing.T) {
	filter := Filter{ByteOffset: new(int64(0))}
	source := "partial"
	filter.Pattern = ""
	body, meta, err := ReadSource(t.Context(), strings.NewReader(source+" end\n"), filter, false)
	if err != nil || string(body) != "partial end\n" || meta.SourceOffset != int64(len(source+" end\n")) {
		t.Fatal("partial line was lost or replayed", string(body), meta, err)
	}
	filter.ByteOffset = new(meta.SourceOffset)
	body, _, err = ReadSource(t.Context(), strings.NewReader(source+" end\nlast fragment"), filter, true)
	if err != nil || string(body) != "last fragment" {
		t.Fatal("completed source lost its final fragment", string(body), err)
	}
}

func TestSourcePagesCrossScanBoundWithoutRepeatingLongRecords(t *testing.T) {
	source := strings.Repeat("x", int(MaxScanBytes)+20) + "\nmarker end\n"
	filter := Filter{ByteOffset: new(int64(0)), Pattern: "marker"}
	var output strings.Builder
	for range 12 {
		body, meta, err := ReadSource(t.Context(), strings.NewReader(source), filter, true)
		if err != nil || meta.ScannedBytes > MaxScanBytes {
			t.Fatal(meta, err)
		}
		output.Write(body)
		filter.ByteOffset = new(meta.SourceOffset)
	}
	if output.String() != "marker end\n" || *filter.ByteOffset != int64(len(source)) {
		t.Fatal("bounded source cursor stalled or replayed", output.String(), *filter.ByteOffset)
	}
}

func TestOpenSourceOmitsBannersAndOlderGenerations(t *testing.T) {
	s := newStore(t, 1<<20)
	entry := native("one")
	for i, text := range []string{"old\n", "old\ncontinued\n", "rotated\n"} {
		if err := s.Assist(t.Context(), "run", entry, AssistCapture{Sequence: int64(i + 1), Source: io.NopCloser(strings.NewReader(text)), Banner: "##### Oberth assist cycle\n"}); err != nil {
			t.Fatal(err)
		}
	}
	capture(t, s, entry, "rotated\nfinal\n")
	source, err := s.OpenSource(t.Context(), "run", entry)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	body, err := io.ReadAll(source)
	if err != nil || string(body) != "rotated\nfinal\n" {
		t.Fatal("native continuation included old bytes or banners", string(body), err)
	}
	entry.PodUID = "replacement"
	if other, err := s.OpenSource(t.Context(), "run", entry); err == nil {
		_ = other.Close()
		t.Fatal("source crossed physical Pod identity")
	}
}
