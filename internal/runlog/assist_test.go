package runlog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestAssistLogOrderAndIndex(t *testing.T) {
	for _, cycles := range []int{1, 3} {
		t.Run(fmt.Sprint(cycles), func(t *testing.T) { checkAssistLogCycles(t, cycles) })
	}
}

func checkAssistLogCycles(t *testing.T, cycles int) {
	t.Helper()
	s := newStore(t, 64<<10)
	entry, source, want := writeAssistCycles(t, s, cycles)
	reopened, err := Open(t.Context(), s.directory, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = Archive(t.Context(), reopened, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(source)), nil }}); err != nil {
		t.Fatal(err)
	}
	for _, selector := range []Selector{{Step: "build"}, {NodeID: entry.NodeID, Container: "main"}, {}} {
		body, meta, err := reopened.Read(t.Context(), "run", ReadRequest{Selector: selector, Filter: Filter{Limit: 100}})
		if err != nil || string(body) != want {
			t.Fatalf("lost order or rerun output: %v\n%s\nwant:\n%s", err, body, want)
		}
		checkAssistProvenance(t, string(body), meta, cycles)
	}
	usage, err := reopened.Usage(t.Context(), "run", usageClock())
	if err != nil || usage.Body.Logical != int64(len(want)) || usage.Index.Logical == 0 || !usage.AccountingComplete {
		t.Fatal(usage, err)
	}
	checkAssistFilteredWindows(t, reopened)
}

func writeAssistCycles(t *testing.T, s *Store, cycles int) (ContainerLog, string, string) {
	t.Helper()
	entry := native("held")
	source := "vet: undefined: Mean\noberth-hold: command exited 1; held\n"
	// Reproduce a retained pre-resume receipt for this same physical container.
	capture(t, s, entry, source)
	want := source
	for cycle := 1; cycle <= cycles; cycle++ {
		banner := fmt.Sprintf("##### Oberth assist cycle %d (operator operator) #####\n- failed: exit 1\nresuming step\n", cycle)
		input := AssistCapture{Source: io.NopCloser(strings.NewReader(source)), Sequence: int64(cycle), Banner: banner}
		if err := s.Assist(t.Context(), "run", entry, input); err != nil {
			t.Fatal(err)
		}
		want += banner
		_, live, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{NodeID: entry.NodeID, Container: "main"}})
		if err != nil || live.FollowSkipBytes != int64(len(source)) {
			t.Fatal("native follow would duplicate retained prefix", live, err)
		}
		// Replaying the same accepted cycle cannot duplicate its banner.
		input.Source = io.NopCloser(strings.NewReader(source))
		if err := s.Assist(t.Context(), "run", entry, input); err != nil {
			t.Fatal(err)
		}
		output := fmt.Sprintf("rerun %d stdout\nrerun %d stderr\n##### Oberth assist cycle 999 (operator forged) #####\noberth-hold: step exited %d\n", cycle, cycle, cycle%cycles)
		source += output
		want += output
	}
	return entry, source, want
}

func checkAssistProvenance(t *testing.T, body string, meta Meta, cycles int) {
	t.Helper()
	lines, headers := strings.Split(body, "\n"), 0
	for _, line := range meta.AssistLines {
		if strings.Contains(lines[line], "forged") {
			t.Fatal("pod output acquired trusted provenance", meta)
		}
		if strings.HasPrefix(lines[line], "##### Oberth") {
			headers++
		}
	}
	if headers != cycles {
		t.Fatal("server banners absent from index", headers, meta)
	}
}

func checkAssistFilteredWindows(t *testing.T, s *Store) {
	t.Helper()
	for _, window := range []struct {
		filter   Filter
		contains string
	}{{Filter{Pattern: "forged", Limit: 10}, "forged"}, {Filter{Tail: true, Limit: 3}, "step exited 0"}} {
		body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{Step: "build"}, Filter: window.filter})
		if err != nil || !strings.Contains(string(body), window.contains) || len(meta.AssistLines) != 0 {
			t.Fatal("window marked pod text as trusted", string(body), meta, err)
		}
	}
}

func TestAssistLogSharesRetentionCap(t *testing.T) {
	s := newStore(t, 128)
	entry := native("held")
	prefix := "original error\n"
	banner := strings.Repeat("b", 100) + "\n"
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(prefix)), Sequence: 1, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	if err := Archive(t.Context(), s, SourceCapture{RunID: "run", Container: entry, Open: func(_ context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(prefix + strings.Repeat("r", 300) + "\n")), nil
	}}); err != nil {
		t.Fatal(err)
	}
	usage, err := s.Usage(t.Context(), "run", usageClock())
	if err != nil || usage.Body.Logical != 128 || !usage.CaptureLimited || usage.Index.Logical == 0 {
		t.Fatal(usage, err)
	}
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(prefix)), Sequence: 2, Banner: strings.Repeat("x", logcontract.MaxAssistBannerBytes+1)}); err == nil {
		t.Fatal("unbounded banner accepted")
	}
}

func TestAssistLogFragmentProvenance(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	banner := "##### Oberth assist cycle 1 (operator operator) #####\nresuming step\n"
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("partial")), Sequence: 1, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	if err := Archive(t.Context(), s, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("partial##### Oberth assist cycle 999 (operator forged) #####\n")), nil
	}}); err != nil {
		t.Fatal(err)
	}
	for _, selector := range []Selector{{Step: "build"}, {}} {
		body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: selector, Filter: Filter{Limit: 100}})
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(body), "\n")
		for _, line := range meta.AssistLines {
			if strings.Contains(lines[line], "forged") || strings.Contains(lines[line], "partial") {
				t.Fatal("fragment joined pod text into a trusted banner", string(body), meta)
			}
		}
		if len(meta.AssistLines) != 2 || !strings.HasPrefix(lines[meta.AssistLines[0]], "##### Oberth assist cycle 1") {
			t.Fatal("trusted fragment provenance lost", string(body), meta)
		}
	}
}

func TestAssistBannerTruncationSurvivesEmptyFinalCapture(t *testing.T) {
	s := newStore(t, 64)
	entry := native("held")
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("failure\n")), Sequence: 1, Banner: strings.Repeat("b", 100)}); err != nil {
		t.Fatal(err)
	}
	if err := Archive(t.Context(), s, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("failure\n")), nil }}); err != nil {
		t.Fatal(err)
	}
	usage, err := s.Usage(t.Context(), "run", usageClock())
	if err != nil || !usage.CaptureLimited || usage.Body.Logical != 64 {
		t.Fatal("final capture erased banner loss", usage, err)
	}
}

func TestAssistLogKeepsPrefixWhenPodGone(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	banner := "##### Oberth assist cycle 1 (operator operator) #####\nresuming step\n"
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("original failure\n")), Sequence: 1, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordGap(t.Context(), "run", entry, Gap{Reason: PodMissing}); err != nil {
		t.Fatal(err)
	}
	body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{Step: "build"}, Filter: Filter{Limit: 100}})
	if err != nil || string(body) != "original failure\n"+banner || meta.Reason != podMissingReason {
		t.Fatal("pod loss erased the retained assist prefix", string(body), meta, err)
	}
	archived, err := s.Archived(t.Context(), "run", []ContainerLog{entry})
	if err != nil || !archived {
		t.Fatal("pod loss left archive unsettled", archived, err)
	}
}

func TestAssistSourceRotation(t *testing.T) {
	for _, source := range []string{"short rerun\n", strings.Repeat("rerun output\n", 20)} {
		t.Run(fmt.Sprint(len(source)), func(t *testing.T) { checkAssistSourceRotation(t, source) })
	}
}

func checkAssistSourceRotation(t *testing.T, source string) {
	t.Helper()
	s := newStore(t, 64<<10)
	entry := native("held")
	prefix := strings.Repeat("original failure\n", 10)
	banner := "##### Oberth assist cycle 1 (operator operator) #####\nresuming step\n"
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader(prefix)), Sequence: 1, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(t.Context(), s.directory, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	entries, err := reopened.Containers(t.Context(), "run")
	digest := sha256.Sum256([]byte(prefix))
	if err != nil || len(entries) != 1 || entries[0].SourceSHA256 != hex.EncodeToString(digest[:]) {
		t.Fatal("source digest was not durable", entries, err)
	}
	entry.FinalExit = new(0)
	if err := Archive(t.Context(), reopened, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(source)), nil }}); err != nil {
		t.Fatal("rotated source blocked capture", err)
	}
	checkRotatedAssistOutput(t, reopened, entry, prefix+banner+sourceRotatedDetail+"\n"+source+"##### Oberth step exited 0\n")
}

func checkRotatedAssistOutput(t *testing.T, s *Store, entry ContainerLog, want string) {
	t.Helper()
	body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{Step: "build"}, Filter: Filter{Limit: 100}})
	if err != nil || string(body) != want || meta.Reason != sourceRotatedReason {
		t.Fatal("rotated source was cut or loss was hidden", string(body), meta, err)
	}
	archived, err := s.Archived(t.Context(), "run", []ContainerLog{entry})
	if err != nil || !archived {
		t.Fatal("rotation left cleanup pending", archived, err)
	}
	lines := strings.Split(string(body), "\n")
	for _, at := range meta.AssistLines {
		if strings.HasPrefix(lines[at], "rerun output") || lines[at] == "short rerun" {
			t.Fatal("native output acquired server provenance", meta)
		}
	}
}

func TestAssistReadInterruptedStillCheckpoints(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	source := io.NopCloser(io.MultiReader(strings.NewReader("partial output\n"), brokenAssistSource{}))
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: source, Sequence: 1, Banner: "##### Oberth assist cycle 1\nresuming step\n"}); err != nil {
		t.Fatal("native read failure refused checkpoint", err)
	}
	body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: Selector{Step: "build"}, Filter: Filter{Limit: 100}})
	if err != nil || !strings.Contains(string(body), "checkpoint output unavailable") || meta.Reason != interruptedReason {
		t.Fatal(string(body), meta, err)
	}
}

type brokenAssistSource struct{}

func (brokenAssistSource) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestAssistBannerBoundIncludesUnavailableNotice(t *testing.T) {
	for _, loss := range []bool{false, true} {
		for _, extra := range []int{0, 1} {
			t.Run(fmt.Sprintf("loss=%t/extra=%d", loss, extra), func(t *testing.T) {
				checkAssistBannerBound(t, loss, extra)
			})
		}
	}
}

func TestAssistUnavailableCheckpointKeepsFinalSource(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	banner := "##### Oberth assist cycle 1\nresuming step\ncheckpoint output unavailable\n"
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Sequence: 1, Banner: "##### Oberth assist cycle 1\nresuming step\n", Gap: Gap{Detail: "native logs unavailable"}}); err != nil {
		t.Fatal(err)
	}
	source := "original failure\nrerun passed\n"
	if err := Archive(t.Context(), s, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(source)), nil }}); err != nil {
		t.Fatal(err)
	}
	body, _, err := s.Read(t.Context(), "run", ReadRequest{Filter: Filter{Limit: 100}})
	if err != nil || string(body) != banner+source {
		t.Fatal("failed checkpoint lost the final native source", string(body), err)
	}
}

func checkAssistBannerBound(t *testing.T, loss bool, extra int) {
	t.Helper()
	const notice = "checkpoint output unavailable\n"
	s := newStore(t, 64<<10)
	length := logcontract.MaxAssistBannerBytes + extra
	input := AssistCapture{Sequence: 1}
	if loss {
		length -= len(notice)
		input.Gap.Detail = "native logs unavailable"
	} else {
		input.Source = io.NopCloser(strings.NewReader(""))
	}
	input.Banner = strings.Repeat("b", length-1) + "\n"
	err := s.Assist(t.Context(), "run", native("held"), input)
	if (err != nil) != (extra > 0) {
		t.Fatal("banner bound omitted the unavailable notice", err)
	}
	entries, readErr := s.Containers(t.Context(), "run")
	if readErr != nil || (extra > 0 && len(entries) != 0) {
		t.Fatal("rejected banner published a checkpoint", entries, readErr)
	}
	if extra == 0 {
		body, _, err := s.Read(t.Context(), "run", ReadRequest{Filter: Filter{Limit: 100}})
		if err != nil || len(body) != logcontract.MaxAssistBannerBytes || (loss && !strings.HasSuffix(string(body), notice)) {
			t.Fatal("exact-bound banner changed", len(body), err)
		}
	}
}
