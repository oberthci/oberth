package runlog

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
)

func failureSummary(t *testing.T, earlier, tail string) string {
	t.Helper()
	result, _, err := earlierFailureLines(t.Context(), strings.NewReader(earlier+tail), []span{{0, int64(len(earlier + tail))}}, failureTail{[]byte(tail), int64(len(earlier))})
	if err != nil {
		t.Fatal(err)
	}
	if len(result) > 4096 || strings.Count(result, "\n") > 40 {
		t.Fatal("failure summary exceeds budget", len(result), strings.Count(result, "\n"))
	}
	return result
}

func TestEarlierFailureLinesKeepGoTestNamesAndTail(t *testing.T) {
	failures := "--- FAIL: TestOne (0.01s)\n    --- FAIL: TestTwo/subtest (0.02s)\n--- FAIL: TestThree (0.03s)\nFAIL\tgithub.com/example/tests\t1.2s\n"
	raw := failures + strings.Repeat("ordinary test output\n", 2600)
	s := newStore(t, 64<<10)
	capture(t, s, native("one"), raw)
	request := ReadRequest{Selector: Selector{Step: "build", StepSet: true}, Filter: Filter{Tail: true, Limit: 200}}
	want, before, err := s.Read(t.Context(), "run", request)
	if err != nil {
		t.Fatal(err)
	}
	request.EarlierFailures = true
	body, after, err := s.Read(t.Context(), "run", request)
	if err != nil || after.Detail != strings.TrimSuffix(failureLinesHeader+failures, "\n") || string(body) != string(want) {
		t.Fatal("failure names or tail changed", after, err)
	}
	if after.ScannedBytes != before.ScannedBytes+after.LineOffsets[0] || after.ScannedBytes > after.ScanLimitBytes {
		t.Fatal("failure scan bytes were not reported", before, after)
	}
	after.ScannedBytes, after.ScanLimitBytes = before.ScannedBytes, before.ScanLimitBytes
	after.Detail = before.Detail
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failure summary changed window metadata", before, after)
	}
}

// Pytest's verbose output puts the test name before FAILED, which can be
// followed immediately by an ANSI reset, a tab, or the end of the record.
func TestEarlierFailureLinesKeepPytestVerboseNames(t *testing.T) {
	for _, suffix := range []string{"", "\t[100%]", "\x1b[0m [100%]"} {
		t.Run(fmt.Sprintf("suffix=%q", suffix), func(t *testing.T) {
			failure := "tests/test_build.py::test_build FAILED" + suffix + "\n"
			s := newStore(t, 64<<10)
			capture(t, s, native("one"), failure+strings.Repeat("later output\n", 2600))
			body, meta, err := s.Read(t.Context(), "run", ReadRequest{
				Selector:        Selector{Step: "build", StepSet: true},
				Filter:          Filter{Tail: true, Limit: 200},
				EarlierFailures: true,
			})
			if err != nil || meta.Detail != strings.TrimSuffix(failureLinesHeader+failure, "\n") || string(body) != strings.Repeat("later output\n", 200) {
				t.Fatalf("pytest failure detail = %q; tail bytes = %d; error = %v", meta.Detail, len(body), err)
			}
		})
	}
}

func TestEarlierFailureLinesBudgets(t *testing.T) {
	t.Run("lines", func(t *testing.T) {
		var lines strings.Builder
		for i := range 60 {
			fmt.Fprintf(&lines, "--- FAIL: Test%d\n", i)
		}
		got := failureSummary(t, lines.String(), "last\n")
		want := failureLinesHeader
		for i := range 38 {
			want += fmt.Sprintf("--- FAIL: Test%d\n", i)
		}
		want += "22 more failure lines omitted.\n"
		if got != want {
			t.Fatal(got)
		}
	})
	t.Run("bytes", func(t *testing.T) {
		line := "Error: " + strings.Repeat("界", 600) + "\n"
		got := failureSummary(t, strings.Repeat(line, 5), "last\n")
		if got != failureLinesHeader+strings.Repeat(line, 2)+"3 more failure lines omitted.\n" {
			t.Fatal(got)
		}
	})
	t.Run("omission needs space", func(t *testing.T) {
		line := "error:" + strings.Repeat("x", 4096-len(failureLinesHeader)-7) + "\n"
		got := failureSummary(t, line+"Error: second\n", "last\n")
		if got != failureLinesHeader+"2 more failure lines omitted.\n" {
			t.Fatal(got)
		}
	})
}

func TestEarlierFailureLinesNoMarkersAndNoTailDuplicates(t *testing.T) {
	for _, text := range []string{"ordinary\n", "\n", "", "almost FAIL without tab\n"} {
		if got := failureSummary(t, text, "last\n"); got != "" {
			t.Fatal(got)
		}
	}
	got := failureSummary(t, "--- FAIL: TestOne\nerror: final\nError: earlier\n", "--- FAIL: TestOne\nerror: final")
	if got != failureLinesHeader+"Error: earlier\n" {
		t.Fatal("tail failure was repeated", got)
	}
	if got := failureSummary(t, "error: suffix\n", "prefix error: suffix\n"); got != failureLinesHeader+"error: suffix\n" {
		t.Fatal("a substring was treated as a duplicate line", got)
	}
	if got := failureSummary(t, "error: \xff\xfe\n", "error: �\n"); got != "" {
		t.Fatal("UTF-8 replacement caused a duplicate tail line", got)
	}
}

func TestEarlierFailureLinesNoMarkersPreservesOutputAndDetail(t *testing.T) {
	s := newStore(t, 64<<10)
	capture(t, s, native("one"), strings.Repeat("ordinary output\n", 3500))
	request := ReadRequest{Selector: Selector{Step: "build", StepSet: true}, Filter: Filter{Tail: true, Limit: 200}}
	want, before, err := s.Read(t.Context(), "run", request)
	if err != nil {
		t.Fatal(err)
	}
	request.EarlierFailures = true
	got, after, err := s.Read(t.Context(), "run", request)
	if err != nil || string(got) != string(want) || before.Detail != after.Detail {
		t.Fatal("marker-free output changed", before, after, err)
	}
}

func TestEarlierFailureLinesStreamsBeyondWindowWithBoundedReads(t *testing.T) {
	source := &generatedFailureSource{size: 16 << 20}
	got, scanned, err := earlierFailureLines(t.Context(), source, []span{{0, source.size}}, failureTail{[]byte("last\n"), source.size})
	if err != nil || got != failureLinesHeader+"error: early\n" || scanned != source.size || source.largest > 4096 {
		t.Fatal("failure scan missed earlier bytes or used an unbounded read", got, scanned, source.largest, err)
	}
}

func TestEarlierFailureLinesSurviveAnEntirelyGiantTail(t *testing.T) {
	s := newStore(t, 12<<20)
	capture(t, s, native("one"), "--- FAIL: TestEarly\nerror: "+strings.Repeat("x", 8<<20)+"\n")
	body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{Step: "build", StepSet: true}, Filter: Filter{Tail: true, Limit: 200}, EarlierFailures: true})
	if err != nil || len(body) != 0 || meta.Detail != "Earlier failure lines:\n--- FAIL: TestEarly\n1 more failure lines omitted." {
		t.Fatal("an omitted tail hid the early failure", len(body), meta, err)
	}
}

type generatedFailureSource struct {
	size    int64
	largest int
}

func (s *generatedFailureSource) ReadAt(p []byte, offset int64) (int, error) {
	s.largest = max(s.largest, len(p))
	n := int(min(int64(len(p)), s.size-offset))
	for i := range n {
		p[i] = 'x'
		at := offset + int64(i)
		if at < int64(len("error: early\n")) {
			p[i] = "error: early\n"[at]
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestEarlierFailureLinesWholeLongRecordsAndMarkers(t *testing.T) {
	for _, marker := range []string{"--- FAIL:", "FAIL\t", "panic:", "FAILED", "Error:", "error:"} {
		t.Run(marker, func(t *testing.T) {
			line := "prefix " + marker + " failure\r\n"
			if got := failureSummary(t, line, "last\n"); got != failureLinesHeader+line {
				t.Fatal(got)
			}
			for split := 1; split < len(marker); split++ {
				giant := strings.Repeat("x", 4096-split) + marker + strings.Repeat("x", 4096) + "\n"
				if got := failureSummary(t, giant, "last\n"); got != failureLinesHeader+"1 more failure lines omitted.\n" {
					t.Fatal("marker split across buffers was lost", split, got)
				}
			}
		})
	}
	// Put the marker across a buffer boundary, after several megabytes of one line.
	long := strings.Repeat("x", (8<<20)+4094) + "--- FAIL: TestGiant\n"
	if got := failureSummary(t, "error: first\n"+long, "last\n"); got != failureLinesHeader+"error: first\n1 more failure lines omitted.\n" {
		t.Fatal("giant failure line was cut or missed", got)
	}
	if got := failureSummary(t, long+"error: after\n", "last\n"); got != failureLinesHeader+"error: after\n1 more failure lines omitted.\n" {
		t.Fatal("giant failure line hid a later whole failure", got)
	}
	if got := failureSummary(t, strings.Repeat("x", 1<<20)+"\nerror: after\n", "last\n"); got != failureLinesHeader+"error: after\n" {
		t.Fatal("giant nonfailure line hid a later failure", got)
	}
}

func TestEarlierFailureLinesScopesSpansAndCancellation(t *testing.T) {
	raw := "error: selected\nerror: foreign\nlast\n"
	spans := []span{{0, 16}, {31, int64(len(raw))}}
	tail := failureTail{[]byte("last\n"), 31}
	got, _, err := earlierFailureLines(t.Context(), strings.NewReader(raw), spans, tail)
	if err != nil || got != failureLinesHeader+"error: selected\n" {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := earlierFailureLines(ctx, strings.NewReader(raw), spans, tail); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, _, err := earlierFailureLines(t.Context(), &failingFailureSource{}, spans, tail); err == nil {
		t.Fatal("ignored source error")
	}
	if _, _, err := earlierFailureLines(t.Context(), strings.NewReader("short"), spans, tail); err == nil {
		t.Fatal("ignored missing retained bytes")
	}
}

type failingFailureSource struct{}

func (*failingFailureSource) ReadAt([]byte, int64) (int, error) { return 0, io.ErrUnexpectedEOF }
