package assistpatch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckpointsOptionalExportCannotRefuseSource(t *testing.T) {
	c, r := sourceCapacityFixture(t)
	r.CheckedDigest = r.Manifest.Patch
	r.ExportParts = map[string]ExportPart{"checks": {Files: map[string]File{"file": {Data: []byte(strings.Repeat("snapshot\n", 1024))}}, CheckedDigest: r.Manifest.Patch}}
	if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
		t.Fatal("optional export prevented a valid source checkpoint", err)
	}
	part := r.ExportParts["checks"]
	if len(part.Files) != 0 || part.Reason == "" {
		t.Fatal("capacity reclamation was not reported to the repair owner", part.Reason)
	}
	got, err := NewCheckpoints(c.directory).Load(t.Context(), r.Manifest.Run, r.Manifest.Chain)
	if err != nil || string(got.Files["file"].Data) != "source repair\n" || got.ExportParts["checks"].Reason == "" || len(got.ExportParts["checks"].Files) != 0 || got.CheckedDigest != "" {
		t.Fatal("reclamation lost source or restrictive provenance", err)
	}
}

func sourceCapacityFixture(t *testing.T) (*Checkpoints, Recovery) {
	t.Helper()
	c := privateCheckpoints(t)
	r := checkpointRecord(t, "run", "source repair\n")
	sourceOnly, err := json.Marshal([]Recovery{r})
	if err != nil {
		t.Fatal(err)
	}
	padding, err := os.CreateTemp(c.directory, "occupied-")
	if err != nil {
		t.Fatal(err)
	}
	if err := padding.Truncate(int64(GlobalBytes - len(sourceOnly) - 1024)); err != nil {
		t.Fatal(err)
	}
	if err := padding.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
		t.Fatal("source-only control did not fit", err)
	}
	if err := os.Remove(filepath.Join(c.directory, CheckpointName(r.Manifest.Run))); err != nil {
		t.Fatal(err)
	}
	return c, r
}
