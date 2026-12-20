package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestCLIHoldExecNextReadsNativeEarlierContribution(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	seedCLIHoldEarlierPatch(t, f.status)
	f.status.config.Pods = unchangedCLIHoldHelper{helper}
	f.status = heldStatusFor(t, f.status.owner, f.status.config, f.status.run.ID)
	h := f.listAndWait(t, 1)
	// The selected native export must refuse; the combined native export works.
	refused := string(f.run(t, 1, "run", "patch", f.status.run.ID, "--step", h.Step, "--json"))
	if !strings.Contains(refused, "step has no patch contribution") {
		t.Fatal(refused)
	}
	out := string(f.run(t, 0, "run", "hold", "exec", f.status.run.ID, "--step", h.Step, "--argv", `["pwd"]`))
	line := cliHoldNext(t, out, "run patch")
	words, _ := shellWords(line)
	out = string(f.run(t, 0, words[1:]...))
	if !strings.Contains(out, "+earlier fix") {
		t.Fatal(line, out)
	}
	_ = cliHoldNext(t, out, "run hold list")
}

type patchPreviewPods interface {
	argojob.Pods
	List(context.Context, meta.ListOptions) (*core.PodList, error)
	Delete(context.Context, string, meta.DeleteOptions) error
}

type unchangedCLIHoldHelper struct{ patchPreviewPods }

func (p unchangedCLIHoldHelper) Exec(ctx context.Context, q argojob.ExecRequest) error {
	if q.Command[1] != "preview" {
		return p.patchPreviewPods.Exec(ctx, q)
	}
	if err := json.NewEncoder(q.Out).Encode(assistpatch.Capture{}); err != nil {
		return err
	}
	_, err := fmt.Fprint(q.Err, "oberth-hold: {\"t\":\"exit\",\"generation\":1,\"operation_id\":\"patch-preview\"}\n")
	return err
}

func seedCLIHoldEarlierPatch(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	db := f.owner.c.store
	r, err := db.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	step := r.Admission.Plan.Entries[0].Path
	if step == "[2].unit" {
		t.Fatal("fixture needs an earlier step")
	}
	s, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{"earlier.txt": {File: assistpatch.File{Data: []byte("earlier fix\n")}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: step, NodeID: "earlier-node", PodUID: "earlier-pod", Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: 1}}
	if err := db.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
	f.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
	rec := assistpatch.Recovery{Manifest: s.Manifest(r.ID, r.Admission.SourceReceipt.Revision.Commit, r.Origin.NativeUID(), q.PodUID), Files: s.Overlay, CheckedDigest: s.Metadata.Digest, ExportParts: map[string]assistpatch.ExportPart{step: {Files: s.Overlay, CheckedDigest: s.Metadata.Digest}}}
	if err := f.config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), rec); err != nil {
		t.Fatal(err)
	}
	r, err = db.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	metadata := s.Metadata
	metadata.Version = 0
	q.Revision = r.Revision
	q.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: r.Origin.NativeUID(), Generation: 1, BeforeDigest: assistpatch.EmptyChain(), AfterDigest: s.Chain, Patch: &metadata}
	if err := db.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
}

func TestCLIHoldExecNextWithSiblingContributions(t *testing.T) {
	f, pods := siblingContributionFixture(t)

	t.Run("unchanged", func(t *testing.T) {
		out := inspectSiblingPatch(t, f, "other", 1)
		if !strings.Contains(out, "step has no patch contribution") || !strings.Contains(out, "combined patch") || strings.Contains(out, "fresh run") {
			t.Fatal(out)
		}
		list := followSiblingNext(t, f, cliHoldNext(t, out, "run hold list"), 0)
		_ = cliHoldNext(t, list, "run resume")
	})
	t.Run("contributing", func(t *testing.T) {
		out := inspectSiblingPatch(t, f, "build", 0)
		if !strings.Contains(out, "+earlier fix") {
			t.Fatal(out)
		}
		_ = followSiblingNext(t, f, cliHoldNext(t, out, "run hold list"), 0)
	})
	t.Run("ambiguous", func(t *testing.T) {
		out, diag, code := runAgreementCLI(t, f, []string{"run", "patch", f.run.ID})
		if code != 1 || !strings.Contains(diag, "select one held step") {
			t.Fatal(code, out, diag)
		}
		_ = followSiblingNext(t, f, cliHoldNext(t, diag, "run hold list"), 0)
	})
	if pods.reruns != 0 || pods.Deletes != 0 {
		t.Fatal("inspection or patch review changed a hold", pods.reruns, pods.Deletes)
	}
}

func siblingContributionFixture(t *testing.T) (*heldStatusFixture, *holdListReleasePods) {
	t.Helper()
	document := strings.Replace(sourceFreeSiblingWorkflow, "      container:", `      inputs:
        artifacts:
          - name: source
            path: /work/src
            mode: 0755
            plugin:
              name: oberth
              key: '{{workflow.parameters.oberth-source}}'
              configuration: '{"version":1,"kind":"main"}'
      container:`, 1)
	seed, siblings, _ := siblingStatusFixture(t, holdWorkflowFixture{document: document, defaultHold: true})
	pods := &holdListReleasePods{siblingStatusPods: siblings}
	pods.other.Status.ContainerStatuses[0].Ready = true
	seedCLIHoldEarlierPatch(t, seed)
	config := seed.config
	config.Pods = unchangedCLIHoldHelper{pods}
	f := heldStatusFor(t, seed.owner, config, seed.run.ID)
	f.patchUsesObservation = true
	observeSecondSibling(t, f, pods)

	raw, diag, code := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID, "--json"})
	var page apicontract.HoldPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil || code != 0 || len(page.Holds) != 2 || !page.Holds[0].Actionable || !page.Holds[1].Actionable {
		t.Fatal("fixture needs two holds", raw, diag, code, err)
	}
	return f, pods
}

func inspectSiblingPatch(t *testing.T, f *heldStatusFixture, step string, want int) string {
	t.Helper()
	out, diag, code := runAgreementCLI(t, f, []string{"run", "hold", "exec", f.run.ID, "--step", step, "--argv", `["pwd"]`})
	if code != 0 {
		t.Fatal(out, diag, code)
	}
	line := cliHoldNext(t, out, "run patch")
	fields, err := readPrinted(t, line)
	if err != nil || fields["step"] != step {
		t.Fatal(out, fields, err)
	}
	return followSiblingNext(t, f, line, want)
}

func followSiblingNext(t *testing.T, f *heldStatusFixture, line string, want int) string {
	t.Helper()
	words, ok := shellWords(line)
	if !ok {
		t.Fatal("invalid next command", line)
	}
	out, diag, code := runAgreementCLI(t, f, words[1:])
	if code != want {
		t.Fatal(line, code, out, diag)
	}
	t.Logf("$ %s\n%s%s", line, out, diag)
	return out + diag
}
