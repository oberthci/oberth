package assistpatch

import (
	"strings"
	"testing"
)

func TestRecordedPatchFormatsApplyExactly(t *testing.T) {
	base := map[string]File{
		"edit": {Data: []byte("old\n")}, "delete": {Data: []byte("gone\n")},
		"exec": {Data: []byte("#!shell\n")}, "empty": {Data: []byte("filled")}, "delete empty": {},
	}
	overlay := map[string]File{
		"edit": {Data: []byte("new without newline")}, "delete": {Deleted: true},
		"exec": {Data: []byte("#!shell\n"), Exec: true}, "empty": {}, "delete empty": {Deleted: true},
		"added empty": {}, "ü.txt": {Data: []byte("a\r\nlast")},
	}
	for _, tc := range []struct {
		name   string
		format PatchFormat
	}{{"released whole-file", PatchFormatWhole}, {"current unified", PatchFormatUnified}} {
		t.Run(tc.name, func(t *testing.T) {
			patch, err := DiffForFormat(base, overlay, tc.format)
			if err != nil {
				t.Fatal(err)
			}
			applyExactDiff(t, base, overlay, patch)
		})
	}
}

func TestCommitPatchBinaryUsesRepositoryObjectFormat(t *testing.T) {
	base := Base{Files: map[string]File{"binary": {Data: []byte{0, 1}}}}
	fix := CommitFiles{Files: map[string]File{"binary": {Data: []byte{0, 2}}}, Paths: map[string]bool{"binary": true}}
	for _, size := range []int{40, 64} {
		fix.Commit = strings.Repeat("a", size)
		state, err := Empty().Replace(1, base, fix)
		if err != nil {
			t.Fatal(err)
		}
		index := strings.Split(string(state.Patch), "\n")[1]
		old, new, found := strings.Cut(strings.TrimPrefix(index, "index "), "..")
		if !found || len(old) != size || len(new) != size {
			t.Fatal("binary patch used a different object-ID format", index, size)
		}
		got, err := DiffForFormat(state.Base, state.Overlay, state.PatchFormat)
		if err != nil || string(got) != string(state.Patch) {
			t.Fatal("recorded format did not reproduce patch bytes", err)
		}
	}
}
