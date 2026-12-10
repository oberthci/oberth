package admissioncontract

import "testing"

func TestPatchOnlyNotice(t *testing.T) {
	for _, reason := range []HoldRefusal{"shared storage", "reads a secret"} {
		e := PlanEntry{HoldPatchOnly: reason}
		if got := e.PatchOnlyNotice(); got != "armed: patch-only ("+string(reason)+")" || len(got) > 40 {
			t.Fatal(got)
		}
	}
	if (PlanEntry{}).PatchOnlyNotice() != "" {
		t.Fatal("ordinary hold labelled patch-only")
	}
}
