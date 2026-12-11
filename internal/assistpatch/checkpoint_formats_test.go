package assistpatch

import (
	"path/filepath"
	"testing"
)

func TestCheckpointFormatsSurvivePruning(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "patches")
	c := NewCheckpoints(directory)
	first := checkpointRecord(t, "run", "first\n")
	first.Manifest.PatchFormat = PatchFormatWhole
	second := checkpointRecord(t, "run", "second\n")
	failed := checkpointRecord(t, "run", "uncommitted\n")
	third := checkpointRecord(t, "run", "third\n")
	for _, w := range []struct {
		before string
		record Recovery
	}{
		{EmptyChain(), first}, {first.Manifest.Chain, second},
		{second.Manifest.Chain, failed}, {second.Manifest.Chain, third},
		{third.Manifest.Chain, third},
	} {
		if err := c.Save(t.Context(), w.before, w.record); err != nil {
			t.Fatal(err)
		}
	}
	c = NewCheckpoints(directory)
	if _, err := c.Load(t.Context(), "run", first.Manifest.Chain); err == nil {
		t.Fatal("obsolete full checkpoint retained")
	}
	for _, r := range []Recovery{first, second, third} {
		format, err := c.Format(t.Context(), "run", r.Manifest.Chain)
		if err != nil || format != r.Manifest.PatchFormat {
			t.Fatal("lost sealed format", r.Manifest.Chain, format, err)
		}
	}
	for _, chain := range []string{failed.Manifest.Chain, EmptyChain()} {
		if _, err := c.Format(t.Context(), "run", chain); err == nil {
			t.Fatal("uncommitted or absent format authorized")
		}
	}
	if err := c.Drop("run"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Format(t.Context(), "run", first.Manifest.Chain); err == nil {
		t.Fatal("format survived run cleanup")
	}
}
