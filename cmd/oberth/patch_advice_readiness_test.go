package main

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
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

func TestPublicRunningPatchAdviceWithUnusableHoldNamesList(t *testing.T) {
	f := newHeldStatusFixture(t)
	w := f.config.Workflows.(*patchWorkflows).Object
	w.Status.Nodes["gone"] = wf.NodeStatus{ID: "gone", Name: w.Name + ".gone", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}
	f.observe(t)
	rows, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(rows) != 1 || rows[0].Actionable || rows[0].Reason != "run is still finishing" {
		t.Fatal("fixture did not observe unusable hold", rows, err)
	}
	const reason = "Selected step is not held."
	const remedy = "List held steps: oberth run hold list <run>."
	checkHoldRefusalMCP(t, liveLogAPI(t, f.svc.Bindings()), holdRefusalCase{"run_patch", apicontract.RunPatchArgs{ID: f.run.ID, Step: "finished"}, reason, remedy})
	_, diagnostic, code := runAgreementCLI(t, f, []string{"run", "patch", f.run.ID, "--step", "finished"})
	if code != 1 || !strings.Contains(strings.Join(strings.Fields(diagnostic), " "), remedy) {
		t.Fatal("CLI patch advice promised an unusable read", code, diagnostic)
	}
	command := strings.TrimSuffix(strings.SplitN(remedy, ": oberth ", 2)[1], ".")
	words := strings.Fields(strings.ReplaceAll(command, "<run>", f.run.ID))
	_, diagnostic, code = runAgreementCLI(t, f, words)
	if code != 0 {
		t.Fatal("printed hold-list command failed through real parsers", code, diagnostic)
	}
}
