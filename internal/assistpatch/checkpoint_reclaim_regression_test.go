package assistpatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestFiftyLargestSavedRepairsAndFiveLiveRunsSurviveRestart(t *testing.T) {
	c := privateCheckpoints(t)
	// Two collections also drop the JSON encoder pools before measuring live heap.
	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	first, second := largestCheckpointStates(t)
	saveLargestCheckpoints(t, c, first, second)
	saved := c
	c = NewCheckpoints(c.directory)
	assertLargestCheckpoints(t, c, []State{first, second})
	fillLargestCheckpointFiles(t, c)
	if err := c.capacity(CheckpointName(largestCheckpointName(50)), checkpointBytesLimit); err != nil {
		t.Fatal("full saved/live workload cannot admit a maximal replacement", err)
	}
	stored := checkpointDiskBytes(t, c)
	if stored+checkpointBytesLimit > GlobalBytes {
		t.Fatal("maximal replacement lacks disk headroom", stored)
	}
	// Keep the smallest 100 MiB-rounded cap with a full replacement allowance.
	if stored+checkpointBytesLimit <= GlobalBytes-(100<<20) {
		t.Fatal("disk cap exceeds the measured workload by another 100 MiB", stored, GlobalBytes)
	}
	t.Logf("persisted checkpoint bytes=%d; replacement allowance=%d; required peak=%d; disk cap=%d", stored, checkpointBytesLimit, stored+checkpointBytesLimit, GlobalBytes)

	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(saved)
	runtime.KeepAlive(c)
	// Retaining even one maximal input body (MaxBytes) must exceed the allowance.
	if after.HeapAlloc > before.HeapAlloc+MaxFile {
		t.Fatalf("checkpoint memory grew with saved runs: before=%d after=%d", before.HeapAlloc, after.HeapAlloc)
	}
	t.Logf("3 real two-repair runs plus 52 measured-size files; retained heap before=%d after=%d", before.HeapAlloc, after.HeapAlloc)

}

func largestCheckpointStates(t *testing.T) (State, State) {
	t.Helper()
	base := map[string]File{}
	for path, size := range map[string]int{"large": MaxFile, "small": MaxBytes - MaxFile} {
		base[path] = File{Data: []byte(strings.Repeat(strings.Repeat("x", 63)+"\n", size/64))}
	}
	changes := map[string]Change{}
	for path, file := range base {
		data := append([]byte(nil), file.Data...)
		copy(data, "new")
		changes[path] = Change{Before: file.Stamp(), File: File{Data: data}}
	}
	s, err := Empty().Fold(1, Capture{Changes: changes}, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	nextChanges := map[string]Change{}
	delivered := map[string]Stamp{}
	for path, file := range s.Overlay {
		data := append([]byte(nil), file.Data...)
		copy(data, "two")
		nextChanges[path] = Change{Before: file.Stamp(), File: File{Data: data}}
		delivered[path] = file.Stamp()
	}
	second, err := s.Fold(2, Capture{Changes: nextChanges, Delivered: delivered}, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, second
}

func saveLargestCheckpoints(t *testing.T, c *Checkpoints, s, second State) {
	t.Helper()
	ended := func(_ context.Context, run string) (time.Time, func(), error) {
		if strings.HasPrefix(run, "saved-") {
			return time.Unix(1, 0), nil, nil
		}
		return time.Time{}, nil, nil
	}
	for _, i := range []int{0, 10, 50} {
		r := Recovery{Manifest: s.Manifest(largestCheckpointName(i), "commit", "native", "pod"), Files: s.Overlay, CheckedDigest: s.Metadata.Digest, ExportParts: map[string]ExportPart{"checks": {Files: s.Overlay, CheckedDigest: s.Metadata.Digest}}}
		if err := c.SaveRetaining(t.Context(), EmptyChain(), r, ended); err != nil {
			t.Fatal(i, err)
		}
		// Retain both write-ahead heads at the maximum body size.
		r.Manifest = second.Manifest(r.Manifest.Run, "commit", "native", "pod")
		r.Files, r.CheckedDigest = second.Overlay, second.Metadata.Digest
		r.ExportParts = map[string]ExportPart{"checks": {Files: second.Overlay, CheckedDigest: second.Metadata.Digest}}
		if err := c.SaveRetaining(t.Context(), s.Chain, r, ended); err != nil {
			t.Fatal(i, err)
		}
	}
}

func assertLargestCheckpoints(t *testing.T, c *Checkpoints, states []State) {
	t.Helper()
	for _, i := range []int{0, 10, 50} {
		for _, expected := range states {
			r, err := c.Load(t.Context(), largestCheckpointName(i), expected.Chain)
			if err != nil || !r.Valid() || len(r.ExportParts["checks"].Files) != 2 || r.ExportParts["checks"].Reason != "" || r.CheckedDigest != expected.Metadata.Digest {
				t.Fatalf("repair %s version %d lost content after restart: %v", largestCheckpointName(i), expected.Metadata.Version, err)
			}
		}
	}
}

func fillLargestCheckpointFiles(t *testing.T, c *Checkpoints) {
	t.Helper()
	for i := range 55 {
		// Measure each manifest run-name length: saved-0, saved-10 and live-0.
		sample := 0
		if i >= 50 {
			sample = 50
		} else if i >= 10 {
			sample = 10
		}
		if i == sample {
			continue
		}
		info, err := os.Stat(filepath.Join(c.directory, CheckpointName(largestCheckpointName(sample))))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(filepath.Join(c.directory, CheckpointName(largestCheckpointName(i))), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		err = f.Truncate(info.Size())
		closed := f.Close()
		if err != nil || closed != nil {
			t.Fatal(err, closed)
		}
	}
}

func checkpointDiskBytes(t *testing.T, c *Checkpoints) int64 {
	t.Helper()
	entries, err := os.ReadDir(c.directory)
	if err != nil {
		t.Fatal(err)
	}
	var stored int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		stored += info.Size()
	}
	return stored
}

func largestCheckpointName(i int) string {
	if i < 50 {
		return fmt.Sprint("saved-", i)
	}
	return fmt.Sprint("live-", i-50)
}

func TestCheckpointPressureNeverReclaimsAnotherLiveExport(t *testing.T) {
	c := privateCheckpoints(t)
	first := checkpointRecord(t, "live", strings.Repeat("source\n", 300))
	first.ExportParts = map[string]ExportPart{"checks": {Files: first.Files}}
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(c.directory, CheckpointName("live")))
	if err != nil {
		t.Fatal(err)
	}
	next := checkpointRecord(t, "next", "source\n")
	body, err := json.Marshal([]Recovery{next})
	if err != nil {
		t.Fatal(err)
	}
	pad, err := os.Create(filepath.Join(c.directory, "occupied"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pad.Truncate(GlobalBytes - info.Size() - int64(len(body)) + 1); err != nil {
		t.Fatal(err)
	}
	if err := pad.Close(); err != nil {
		t.Fatal(err)
	}
	err = c.Save(t.Context(), EmptyChain(), next)
	if err == nil {
		t.Fatal("live source capacity exceeded")
	}
	if !strings.Contains(publicerr.Classify(err).Remedy(), "Cancel") {
		t.Fatal("capacity refusal gives no recovery action", err)
	}
	got, err := c.Load(t.Context(), "live", first.Manifest.Chain)
	if err != nil || len(got.ExportParts["checks"].Files) == 0 {
		t.Fatal("another live repair was reclaimed", err)
	}
}

func TestTotalBoundsNamesAggregate(t *testing.T) {
	root, path, _, _, _ := boundFixture(t, "total")
	_, err := CollectSource(t.Context(), root, Snapshot{}, SourcePolicy{})
	detail := publicerr.Classify(err).Detail
	if !strings.Contains(detail, "total") || !strings.Contains(detail, path) {
		t.Fatal("aggregate bytes look like one file's size", detail)
	}
}
