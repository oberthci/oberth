package assistpatch

import (
	"syscall"
	"testing"
)

func TestCheckpointSaveWithoutInodeCounts(t *testing.T) {
	for _, tc := range []struct {
		name                string
		files, free, blocks uint64
		refused             bool
	}{
		{"uncounted", 0, 0, 500 << 18, false},
		{"exhausted", 100, 0, 500 << 18, true},
		{"reserve", 100, 1, 500 << 18, true},
		{"counted", 100, 2, 500 << 18, false},
		{"uncounted-no-bytes", 0, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := privateCheckpoints(t)
			c.freeSpace = func(string) (checkpointSpace, error) {
				return checkpointStatSpace(syscall.Statfs_t{Bsize: 4096, Bavail: tc.blocks, Files: tc.files, Ffree: tc.free})
			}
			r := checkpointRecord(t, "run", "source repair\n")
			err := c.Save(t.Context(), EmptyChain(), r)
			if (err != nil) != tc.refused {
				t.Fatal("incorrect inode or byte admission", err)
			}
			if err == nil {
				if _, err := c.Load(t.Context(), r.Manifest.Run, r.Manifest.Chain); err != nil {
					t.Fatal("admitted checkpoint is unreadable", err)
				}
			}
		})
	}
}
