package argojob_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
)

func TestNativeConditionedChildStartsOnlyAfterDecision(t *testing.T) {
	w := secretWorkflow()
	w.Spec.Templates[1].Metadata.Annotations[argoworkflow.SecretPathsAnnotation] = "public/key,public/sibling"
	conditioned, ordinary := selectedGrant(), selectedGrant()
	conditioned.DefaultBranchOnly, ordinary.Path = true, "public/sibling"
	directory := t.TempDir()
	for _, delivered := range []bool{false, true} {
		grant := conditioned
		if !delivered {
			grant.State, grant.WithheldReason = admissioncontract.StateUnknown, admissioncontract.CredentialWithheldReason
		}
		p, err := prepareSelectedSecrets(t, w, []admissioncontract.GrantEvidence{grant, ordinary}, argoworkflow.Policy{})
		if err != nil {
			t.Fatal(err)
		}
		native := p.View().Workflow
		name := "decision.json"
		if !delivered {
			native.Spec.Suspend, name = new(true), "parent.json"
		}
		raw, err := json.Marshal(native)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthConditionedChildPods$")
	command.Env = append(os.Environ(), "OBERTH_CONDITION_CASES="+directory)
	if raw, err := controllertest.Output(command); err != nil {
		t.Fatalf("native child decision: %v\n%s", err, raw)
	}
}
