package argojob

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPatchExportLiveOnlyCapacityNamesLimitAndRemedy(t *testing.T) {
	f := newPatchFixture(t)
	directory := filepath.Join(t.TempDir(), "checkpoints")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	padding, err := os.CreateTemp(directory, "occupied-")
	if err != nil {
		t.Fatal(err)
	}
	if err := padding.Truncate(assistpatch.GlobalBytes - 512<<10); err != nil {
		t.Fatal(err)
	}
	if err := padding.Close(); err != nil {
		t.Fatal(err)
	}
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte(strings.Repeat("repair\n", 32<<10)), 0644); err != nil {
		t.Fatal(err)
	}
	err = f.fold(t, h)
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != "assist checkpoint limit reached" || !strings.Contains(p.Remedy(), "2200 MiB / 256 runs") || !strings.Contains(p.Remedy(), "Cancel") {
		t.Fatal("live-only capacity refusal is not actionable", err)
	}
}
