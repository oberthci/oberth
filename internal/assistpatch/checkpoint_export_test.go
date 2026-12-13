package assistpatch

import (
	"testing"
)

func TestCheckpointDiskRestrictionOverridesLiveExportSnapshot(t *testing.T) {
	c := privateCheckpoints(t)
	r := checkpointRecord(t, "run", "source\n")
	r.ExportParts = map[string]ExportPart{"checks": {Reason: "patch export storage reclaimed"}}
	if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
		t.Fatal(err)
	}
	next := checkpointRecord(t, "run", "next source\n")
	next.ExportParts = map[string]ExportPart{"later": {Files: next.Files}}
	if err := c.Save(t.Context(), r.Manifest.Chain, next); err != nil {
		t.Fatal(err)
	}
	if part := next.ExportParts["later"]; part.Reason == "" || len(part.Files) > 0 {
		t.Fatal("v0.30.51 restriction lost on upgrade")
	}
}
