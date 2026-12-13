package assistpatch

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func generatedFile(size int) []byte {
	b := bytes.Repeat([]byte{'x'}, size)
	for i := 63; i < len(b); i += 64 {
		b[i] = '\n'
	}
	return b
}

func TestPatchBoundsGuideAndMemoryBudget(t *testing.T) {
	raw, err := os.ReadFile("../api/skills/oberth-ci/references/hold-details.md")
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Overlay: %d text files; %d MiB/file, %d MiB total; diff %d MiB; helper %d MiB.", MaxFiles, MaxFile>>20, MaxBytes>>20, MaxPatchBytes>>20, MaxWire>>20)
	if !strings.Contains(strings.Join(strings.Fields(string(raw)), " "), want) {
		t.Fatal("guide differs from code:", want)
	}
	// Offsets for both newline-dense files, both bodies and output growth.
	if WorkBytes < 8*MaxFile+2*MaxBytes+2*MaxPatchBytes {
		t.Fatal("work reservation is below bounded comparison storage")
	}
	if 5*(WorkBytes+3*MaxBytes+MaxPatchBytes)+5*4096 > MemoryBytes {
		t.Fatal("five maximum repairs exceed aggregate accounting")
	}
}

func TestComparisonBudgetPreservesRecordedSmallFiles(t *testing.T) {
	for _, size := range []int{0, 1, 100000, 1 << 20} {
		if comparisonWork(size) != 4<<20 {
			t.Fatal("recorded canonical work floor changed", size)
		}
	}
	if comparisonWork(MaxFile) != 4*MaxFile {
		t.Fatal("larger file work did not scale")
	}
}

func TestLargeGeneratedDiffAllocationBudget(t *testing.T) {
	base := File{Data: bytes.Repeat([]byte{'\n'}, MaxFile)}
	fixed := File{Data: bytes.Clone(base.Data)}
	fixed.Data[0], fixed.Data[len(fixed.Data)-2] = 'a', 'z'
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	patch, err := Diff(map[string]File{"f": base}, map[string]File{"f": fixed})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated+2*MaxBytes+2*MaxPatchBytes > WorkBytes {
		t.Fatalf("comparison allocated %d; reservation %d", allocated, WorkBytes)
	}
	t.Logf("diff allocations=%d; body/output allowance=%d; reservation=%d bytes", after.TotalAlloc-before.TotalAlloc, 2*MaxBytes+2*MaxPatchBytes, WorkBytes)
	if len(patch) > 1024 {
		t.Fatal("localized edits became a whole-file patch", len(patch))
	}
}

func TestDiffOutputBufferStaysBounded(t *testing.T) {
	var b patchBuffer
	data := bytes.Repeat([]byte{'x'}, MaxFile)
	for range 3 {
		_, _ = b.Write(data)
		_ = b.WriteByte('\n')
		_, _ = b.WriteString("tail")
	}
	if b.Len() > MaxPatchBytes || b.size <= MaxPatchBytes {
		t.Fatal("diff buffer bound", b.Len(), b.size)
	}
}

type oversizedText struct{ read int }

func (r *oversizedText) Read(p []byte) (int, error) {
	if r.read == MaxFile+2 {
		return 0, io.EOF
	}
	p = p[:min(len(p), MaxFile+2-r.read)]
	for i := range p {
		p[i] = 'x'
	}
	r.read += len(p)
	return len(p), nil
}

func TestHostileFileReadStopsAtBound(t *testing.T) {
	r := new(oversizedText)
	_, err := readBoundedText(r, "generated/endless.txt")
	if r.read != MaxFile+1 || err == nil || !strings.Contains(publicerr.Classify(err).Detail, "generated/endless.txt") {
		t.Fatal("hostile stream was not stopped", r.read, err)
	}
}

func TestArchivePreflightsBodyBounds(t *testing.T) {
	for _, size := range []int{MaxFile + 1, 2} {
		r := baseReader{wanted: map[string]bool{"f": true}, total: MaxBytes - 1}
		input := new(oversizedText)
		err := r.entry(&tar.Header{Name: "f", Typeflag: tar.TypeReg, Size: int64(size)}, input)
		if err == nil || input.read != 0 {
			t.Fatal("oversized archive body read before bounds", size, input.read, err)
		}
	}
}

type changedSizeInfo struct {
	fs.FileInfo
	size int64
}

func (i changedSizeInfo) Size() int64 { return i.size }

type changedSizeEntry struct{ fs.DirEntry }

func (e changedSizeEntry) Info() (fs.FileInfo, error) {
	i, err := e.DirEntry.Info()
	return changedSizeInfo{i, MaxFile + 1}, err
}

func TestSnapshotRefusesGrowthAfterStat(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f", []byte("text"))
	info, err := os.Stat(filepath.Join(root, "f"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fileStamp(t.Context(), filepath.Join(root, "f"), changedSizeInfo{info, info.Size() - 1}); err == nil {
		t.Fatal("snapshot accepted a file that grew after stat")
	}
}

func TestCapturePreflightsSizeBeforeHashRead(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f", nil)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	before := Snapshot{}
	inv := inventory{ctx: t.Context(), before: &before}
	// This pathname cannot be opened. Oversized metadata must decide first.
	_, err = inv.stamp(filepath.Join(root, "missing"), "generated/large.txt", changedSizeEntry{entries[0]})
	if p := publicerr.Classify(err); p.Reason() != FileBoundsReason || !strings.Contains(p.Detail, "generated/large.txt") {
		t.Fatal("oversized metadata reached the body read", err)
	}
}

func TestLargeGeneratedFilesCaptureAndRecover(t *testing.T) {
	root := t.TempDir()
	base := map[string]File{}
	for name, size := range map[string]int{"generated/large.txt": 5 << 20, "generated/small.txt": 2 << 20} {
		base[name] = File{Data: generatedFile(size)}
		put(t, root, name, base[name].Data)
	}
	before, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range base {
		b := bytes.Clone(f.Data)
		b[0] = 'y'
		put(t, root, name, b)
	}
	capture, err := CollectSource(t.Context(), root, before, SourcePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	checkLargeCaptureRecovery(t, capture, base)
}

func checkLargeCaptureRecovery(t *testing.T, capture Capture, base map[string]File) {
	t.Helper()
	wire, err := json.Marshal(capture)
	if err != nil || len(wire) > MaxWire {
		t.Fatal("capture does not fit helper", len(wire), err)
	}
	var transported Capture
	if err = json.Unmarshal(wire, &transported); err != nil {
		t.Fatal(err)
	}
	state, err := Empty().Fold(1, transported, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Patch) > 1024 || len(state.Overlay) != 2 {
		t.Fatal("large files did not produce a small diff", len(state.Patch))
	}
	recovery := Recovery{Manifest: state.Manifest("run", "commit", "native", "pod"), Files: state.Overlay}
	checkpoints := NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	if err = checkpoints.Save(t.Context(), EmptyChain(), recovery); err != nil {
		t.Fatal(err)
	}
	restored, err := checkpoints.Load(t.Context(), "run", state.Chain)
	if err != nil || !restored.Valid() {
		t.Fatal("large checkpoint refused", err)
	}
	for name, f := range restored.Files {
		if !bytes.Equal(f.Data, transported.Changes[name].File.Data) {
			t.Fatal("recovery changed file", name)
		}
	}
}

func TestPatchBoundsNamePathSizeLimit(t *testing.T) {
	for _, kind := range []string{"file", "total", "count"} {
		t.Run(kind, func(t *testing.T) {
			root, name, size, limit, unit := boundFixture(t, kind)
			_, err := CollectSource(t.Context(), root, Snapshot{}, SourcePolicy{})
			p := publicerr.Classify(err)
			for _, part := range []string{name, fmt.Sprint(size), fmt.Sprint(limit), unit} {
				if err == nil || !strings.Contains(p.Detail, part) {
					t.Fatalf("missing %q in bounds refusal: %v", part, err)
				}
			}
			if !strings.Contains(p.Remedy(), "Push") {
				t.Fatal("refusal has no next step", err)
			}
		})
	}
}

func boundFixture(t *testing.T, kind string) (root, name string, size, limit int64, unit string) {
	t.Helper()
	root = t.TempDir()
	name, size, limit, unit = "generated/large.txt", int64(MaxFile+1), int64(MaxFile), "bytes"
	switch kind {
	case "file":
		put(t, root, name, nil)
		if err := os.Truncate(filepath.Join(root, name), size); err != nil {
			t.Fatal(err)
		}
	case "total":
		name, size, limit = "b.txt", int64(MaxBytes+1), int64(MaxBytes)
		put(t, root, "a.txt", bytes.Repeat([]byte{'x'}, MaxFile))
		put(t, root, name, bytes.Repeat([]byte{'x'}, MaxBytes-MaxFile+1))
	case "count":
		name, size, limit, unit = fmt.Sprintf("%03d.txt", MaxFiles), int64(MaxFiles+1), int64(MaxFiles), "files"
		for i := 0; i <= MaxFiles; i++ {
			put(t, root, fmt.Sprintf("%03d.txt", i), nil)
		}
	}
	return root, name, size, limit, unit
}
