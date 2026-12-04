package assistpatch

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

type indexFixture struct {
	version uint32
	wide    bool
	stat    byte
	oid     byte
	flags   uint16
	ext     string
}

func testGitIndex(f indexFixture) []byte {
	data := append([]byte("DIRC"), binary.BigEndian.AppendUint32(nil, f.version)...)
	data = binary.BigEndian.AppendUint32(data, 3)
	previous := ""
	for _, name := range []string{"dir/" + strings.Repeat("a", 140) + "1", "dir/" + strings.Repeat("a", 140) + "2", "z"} {
		entry := bytes.Repeat([]byte{f.stat}, 40)
		binary.BigEndian.PutUint32(entry[24:28], 0100644)
		size := sha1.Size
		if f.wide {
			size = sha256.Size
		}
		entry = append(entry, bytes.Repeat([]byte{f.oid}, size)...)
		flags := uint16(len(name)) | f.flags&0xb000
		if f.flags&0x600 != 0 {
			flags |= 0x4000
		}
		entry = binary.BigEndian.AppendUint16(entry, flags)
		if flags&0x4000 != 0 {
			entry = binary.BigEndian.AppendUint16(entry, (f.flags&0x600)<<4)
		}
		if f.version == 4 {
			common := 0
			for common < min(len(name), len(previous)) && name[common] == previous[common] {
				common++
			}
			n := len(previous) - common
			encoded := []byte{byte(n & 127)}
			for n >= 128 {
				n = (n >> 7) - 1
				encoded = append([]byte{byte(n) | 128}, encoded...)
			}
			entry = append(entry, encoded...)
			entry = append(entry, name[common:]...)
		} else {
			entry = append(entry, name...)
		}
		entry = append(entry, 0)
		if f.version != 4 {
			entry = append(entry, make([]byte, (8-len(entry)%8)%8)...)
		}
		data = append(data, entry...)
		previous = name
	}
	if f.ext != "" {
		data = append(data, f.ext...)
		data = binary.BigEndian.AppendUint32(data, uint32(f.stat))
		data = append(data, bytes.Repeat([]byte{f.stat}, int(f.stat))...)
	}
	return sealTestIndex(data, f.wide)
}

func sealTestIndex(data []byte, wide bool) []byte {
	if wide {
		sum := sha256.Sum256(data)
		return append(data, sum[:]...)
	}
	sum := sha1.Sum(data)
	return append(data, sum[:]...)
}

func TestAssistPatchIndexStatRefreshCaptures(t *testing.T) {
	for _, version := range []uint32{2, 3, 4} {
		for _, wide := range []bool{false, true} {
			t.Run(fmt.Sprintf("v%d/sha256=%t", version, wide), func(t *testing.T) {
				root := t.TempDir()
				f := indexFixture{version: version, wide: wide}
				put(t, root, ".git/index", testGitIndex(f))
				put(t, root, "z", []byte("unchanged\n"))
				before, err := SnapshotRoot(t.Context(), root)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(filepath.Join(root, "z"), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
					t.Fatal(err)
				}
				f.stat, f.ext = 7, "TREE"
				put(t, root, ".git/index", testGitIndex(f))
				put(t, root, "fix", []byte("reviewed\n"))
				capture := collectTest(t, root, before)
				if len(capture.Changes) != 1 || string(capture.Changes["fix"].File.Data) != "reviewed\n" {
					t.Fatal("stat refresh changed capture", capture)
				}
			})
		}
	}
}

func TestAssistPatchIndexSemanticChangesRefuse(t *testing.T) {
	for _, change := range []string{"oid", "path", "mode", "stage", "assume-valid", "skip-worktree", "intent-to-add", "link", "sdir"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			f := indexFixture{version: 3}
			put(t, root, ".git/index", testGitIndex(f))
			before, err := SnapshotRoot(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "oid":
				f.oid = 1
			case "stage", "assume-valid", "skip-worktree", "intent-to-add":
				f.flags = map[string]uint16{"stage": 0x1000, "assume-valid": 0x8000, "skip-worktree": 0x400, "intent-to-add": 0x200}[change]
			case "link", "sdir":
				f.ext = change
			}
			data := testGitIndex(f)
			if change == "path" || change == "mode" {
				offset := 24 + 12
				if change == "path" {
					offset = 62 + 12
				}
				data[offset] ^= 1
				data = sealTestIndex(data[:len(data)-sha1.Size], false)
			}
			put(t, root, ".git/index", data)
			_, err = CollectSource(t.Context(), root, before, SourcePolicy{})
			if err == nil || publicerr.Classify(err).Reason() != GitMetadataReason {
				t.Fatal("index change accepted", err)
			}
		})
	}
}

func TestAssistIndexCachesAndEncodingAreEquivalent(t *testing.T) {
	want, err := gitIndexDigest(testGitIndex(indexFixture{version: 2}))
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"", "TREE", "UNTR", "FSMN", "REUC", "EOIE", "IEOT"} {
		for _, version := range []uint32{2, 3, 4} {
			got, err := gitIndexDigest(testGitIndex(indexFixture{version: version, stat: 3, ext: ext}))
			if err != nil || got != want {
				t.Fatalf("v%d/%s: %s %v", version, ext, got, err)
			}
		}
	}
}

func TestAssistIndexMalformedRefuses(t *testing.T) {
	valid := testGitIndex(indexFixture{version: 4})
	for n := range len(valid) {
		if _, err := gitIndexDigest(valid[:n]); err == nil {
			t.Fatalf("accepted truncated index at %d", n)
		}
	}
	for n := 12; n < len(valid)-sha1.Size; n++ {
		data := sealTestIndex(bytes.Clone(valid[:n]), false)
		if _, err := gitIndexDigest(data); err == nil {
			t.Fatalf("accepted truncated entries with valid checksum at %d", n)
		}
	}
	for _, version := range []uint32{0, 1, 5} {
		if _, err := gitIndexDigest(testGitIndex(indexFixture{version: version})); err == nil {
			t.Fatal("accepted version", version)
		}
	}
	for _, offset := range []int{8, 12 + 62, len(valid) - 1} {
		data := bytes.Clone(valid)
		data[offset] = 255
		if offset != len(valid)-1 {
			data = sealTestIndex(data[:len(data)-sha1.Size], false)
		}
		if _, err := gitIndexDigest(data); err == nil {
			t.Fatal("accepted malformed index at", offset)
		}
	}
	for _, ext := range []string{"TREE", "NEWW", "neww"} {
		data := testGitIndex(indexFixture{version: 2, ext: ext})
		binary.BigEndian.PutUint32(data[len(data)-sha1.Size-4:len(data)-sha1.Size], 1)
		if _, err := gitIndexDigest(sealTestIndex(data[:len(data)-sha1.Size], false)); err == nil {
			t.Fatal("accepted truncated extension", ext)
		}
	}
}
