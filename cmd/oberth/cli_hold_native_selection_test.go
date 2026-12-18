package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCLIHoldExecNextReadsNativeEarlierContribution(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	seedCLIHoldEarlierPatch(t, f)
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

type unchangedCLIHoldHelper struct{ *productionHelper }

func (p unchangedCLIHoldHelper) Exec(ctx context.Context, q argojob.ExecRequest) error {
	if q.Command[1] != "preview" {
		return p.productionHelper.Exec(ctx, q)
	}
	if err := json.NewEncoder(q.Out).Encode(assistpatch.Capture{}); err != nil {
		return err
	}
	_, err := fmt.Fprint(q.Err, "oberth-hold: {\"t\":\"exit\",\"generation\":1,\"operation_id\":\"patch-preview\"}\n")
	return err
}

func seedCLIHoldEarlierPatch(t *testing.T, f *productionChain) {
	t.Helper()
	db := f.status.owner.c.store
	r, err := db.Run(t.Context(), f.status.run.ID)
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
	f.status.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
	rec := assistpatch.Recovery{Manifest: s.Manifest(r.ID, r.Admission.SourceReceipt.Revision.Commit, r.Origin.NativeUID(), q.PodUID), Files: s.Overlay, CheckedDigest: s.Metadata.Digest, ExportParts: map[string]assistpatch.ExportPart{step: {Files: s.Overlay, CheckedDigest: s.Metadata.Digest}}}
	if err := f.status.config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), rec); err != nil {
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
