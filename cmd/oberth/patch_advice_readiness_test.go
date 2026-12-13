package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestPublicRunningPatchAdviceNamesWorkingCombinedRead(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	const reason = "Selected step is not held."
	const remedy = "Read the combined patch: oberth run patch <run>."
	checkHoldRefusalMCP(t, liveLogAPI(t, f.svc.Bindings()), holdRefusalCase{"run_patch", apicontract.RunPatchArgs{ID: f.run.ID, Step: "finished"}, reason, remedy})
	_, diagnostic, code := runAgreementCLI(t, f, []string{"run", "patch", f.run.ID, "--step", "finished"})
	if code != 1 || !strings.Contains(strings.Join(strings.Fields(diagnostic), " "), remedy) {
		t.Fatal("CLI patch advice lost combined read", code, diagnostic)
	}
	command := strings.TrimSuffix(strings.SplitN(remedy, ": oberth ", 2)[1], ".")
	words := strings.Fields(strings.ReplaceAll(command, "<run>", f.run.ID))
	out, diagnostic, code := runAgreementCLI(t, f, words)
	if code != 0 || !strings.Contains(out, patchChannelCanary) {
		t.Fatal("printed patch command failed through real parsers", code, out, diagnostic)
	}
}
