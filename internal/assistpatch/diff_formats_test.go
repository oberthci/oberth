package assistpatch

import "testing"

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
