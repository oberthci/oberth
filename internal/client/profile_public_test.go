package client

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestInspectionFilePolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "installation.json")
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		mode    fs.FileMode
		links   uint16
		foreign bool
		size    int64
		want    bool
	}{
		{"private", 0600, 1, false, 2, true}, {"read only", 0400, 1, false, 2, true},
		{"write only", 0200, 1, false, 2, true}, {"no permissions", 0, 1, false, 2, true},
		{"group readable", 0640, 1, false, 2, false}, {"public", 0644, 1, false, 2, false},
		{"owner executable", 0700, 1, false, 2, false}, {"setuid", fs.ModeSetuid | 0600, 1, false, 2, false},
		{"symlink", fs.ModeSymlink | 0600, 1, false, 2, false}, {"directory", fs.ModeDir | 0600, 1, false, 2, false},
		{"fifo", fs.ModeNamedPipe | 0600, 1, false, 2, false}, {"unlinked", 0600, 0, false, 2, false},
		{"hardlinked", 0600, 2, false, 2, false}, {"foreign", 0600, 1, true, 2, false},
		{"limit", 0600, 1, false, 1 << 20, true}, {"over limit", 0600, 1, false, 1<<20 + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stat := *info.Sys().(*syscall.Stat_t)
			// Nlink differs in width between Darwin and Linux.
			switch tc.links {
			case 0:
				stat.Nlink = 0
			case 1:
				stat.Nlink = 1
			case 2:
				stat.Nlink = 2
			}
			if tc.foreign {
				stat.Uid++
			}
			got := inspectionInfo{FileInfo: info, mode: tc.mode, size: tc.size, stat: stat}
			if safeInspectionFile(got) != tc.want {
				t.Fatal("incorrect inspection policy")
			}
		})
	}
	if safeInspectionFile(nil) {
		t.Fatal("missing file accepted")
	}
}

type inspectionInfo struct {
	fs.FileInfo
	mode fs.FileMode
	size int64
	stat syscall.Stat_t
}

func (i inspectionInfo) Mode() fs.FileMode { return i.mode }
func (i inspectionInfo) Size() int64       { return i.size }
func (i inspectionInfo) Sys() any          { return &i.stat }
