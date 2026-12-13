package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
)

func TestPublicRunningPatchWithoutHoldNamesTerminalRead(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
	const reason = "Patch is readable after the run ends."
	const remedy = "Read the patch after the run ends: oberth run patch <run>."
	server := liveLogAPI(t, f.svc.Bindings())
	checkHoldRefusalMCP(t, server, holdRefusalCase{"run_patch", apicontract.RunPatchArgs{ID: f.run.ID}, reason, remedy})
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "patch", f.run.ID})
	if code != 1 || out != "" || !strings.HasPrefix(diagnostic, reason+"\n") || !strings.Contains(strings.Join(strings.Fields(diagnostic), " "), remedy) {
		t.Fatal("patch refusal needs one truthful line", code, out, diagnostic)
	}
}
