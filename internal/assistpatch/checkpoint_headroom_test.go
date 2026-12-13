package assistpatch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckpointExportAdmissionReservesReplacementHeadroom(t *testing.T) {
	c, first := exportHeadroomFixture(t, 128)
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	part := first.ExportParts["checks"]
	if len(part.Files) != 0 || part.Reason == "" {
		t.Fatal("export consumed reserved source replacement headroom")
	}
}

func TestCheckpointPublishedExportReclaimedBeforeNextSource(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "restart"}[restart], func(t *testing.T) { checkPublishedExportHeadroom(t, restart) })
	}
}

func checkPublishedExportHeadroom(t *testing.T, restart bool) {
	t.Helper()
	c, first := exportHeadroomFixture(t, -256)
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	saved, err := c.Load(t.Context(), "run", first.Manifest.Chain)
	if err != nil || len(saved.ExportParts["checks"].Files) == 0 {
		t.Fatal("fixture did not retain optional bodies", err)
	}
	if restart {
		c = NewCheckpoints(c.directory)
	}
	next := checkpointRecord(t, "run", strings.Repeat("next source\n", 200))
	next.ExportParts = map[string]ExportPart{"checks": {Files: next.Files}}
	if err := c.Save(t.Context(), first.Manifest.Chain, next); err != nil {
		t.Fatal("published export refused the next source", err)
	}
	for _, expected := range []Recovery{first, next} {
		got, err := NewCheckpoints(c.directory).Load(t.Context(), "run", expected.Manifest.Chain)
		if err != nil || !got.Valid() || string(got.Files["file"].Data) != string(expected.Files["file"].Data) || got.ExportParts["checks"].Reason == "" || len(got.ExportParts["checks"].Files) != 0 {
			t.Fatal("compaction lost source or restriction", err)
		}
	}
}

func TestCheckpointDiskRestrictionOverridesLiveExportSnapshot(t *testing.T) {
	c, first := exportHeadroomFixture(t, -256)
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	other := checkpointRecord(t, "other", "other source\n")
	if err := c.Save(t.Context(), EmptyChain(), other); err != nil {
		t.Fatal(err)
	}
	next := checkpointRecord(t, "run", "next source\n")
	next.ExportParts = map[string]ExportPart{"later": {Files: next.Files}}
	if err := c.Save(t.Context(), first.Manifest.Chain, next); err != nil {
		t.Fatal(err)
	}
	if len(next.ExportParts["later"].Files) != 0 || next.ExportParts["later"].Reason == "" {
		t.Fatal("live state erased a persisted unknown origin")
	}
}

func exportHeadroomFixture(t *testing.T, shortfall int) (*Checkpoints, Recovery) {
	t.Helper()
	c := privateCheckpoints(t)
	first := checkpointRecord(t, "run", strings.Repeat("old source\n", 200))
	first.ExportParts = map[string]ExportPart{"checks": {Files: map[string]File{"large": {Data: []byte(strings.Repeat("a", MaxFile))}, "small": {Data: []byte(strings.Repeat("b", MaxBytes-MaxFile))}}}}
	full, err := json.Marshal([]Recovery{first})
	if err != nil {
		t.Fatal(err)
	}
	pad, err := os.Create(filepath.Join(c.directory, "occupied.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pad.Truncate(int64(GlobalBytes - len(full) - checkpointSourceHeadroom + shortfall)); err != nil {
		t.Fatal(err)
	}
	if err := pad.Close(); err != nil {
		t.Fatal(err)
	}
	return c, first
}

func TestCheckpointRunLimitDoesNotReclaimPublishedExports(t *testing.T) {
	c := privateCheckpoints(t)
	first := checkpointRecord(t, "run", "source\n")
	first.ExportParts = map[string]ExportPart{"checks": {Files: first.Files}}
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 255; i++ {
		if err := os.WriteFile(filepath.Join(c.directory, fmt.Sprint("occupied-", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, "another", "source\n")); err == nil {
		t.Fatal("run count exceeded")
	}
	got, err := c.Load(t.Context(), "run", first.Manifest.Chain)
	if err != nil || len(got.ExportParts["checks"].Files) == 0 {
		t.Fatal("run count refusal discarded unrelated export", err)
	}
}
