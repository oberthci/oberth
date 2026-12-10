package argojob_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestHoldArmingFloor(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		total   int
		armed   int
	}{
		{"go-tools-init-mirror", 5, 5},
		{"artifact-chains", 4, 4},
		{"secret-producers", 5, 3},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			document, err := os.ReadFile("testdata/hold-arming/" + tc.fixture + ".yaml")
			compositionOK(t, err)
			view := prepareDeadlineDocument(t, document).View()
			checkArmingFloor(t, view.Plan, tc.armed, tc.total)
			if tc.fixture == "secret-producers" {
				checkSecretProducerArming(t, view.Plan)
			}
			checkArmedWrappers(t, view)
		})
	}
}

func checkArmingFloor(t *testing.T, plan admissioncontract.Plan, wantArmed, wantTotal int) {
	t.Helper()
	armed := 0
	for _, entry := range plan.Entries {
		if entry.HoldArmed {
			armed++
		}
		t.Logf("%s: armed=%t reason=%q", entry.Path, entry.HoldArmed, entry.HoldRefusal)
	}
	t.Logf("%d/%d armed steps", armed, len(plan.Entries))
	if armed != wantArmed || len(plan.Entries) != wantTotal {
		t.Errorf("arming floor changed: got %d/%d, want %d/%d", armed, len(plan.Entries), wantArmed, wantTotal)
	}
}

func checkArmedWrappers(t *testing.T, view admissioncontract.PreparedView) {
	t.Helper()
	for _, template := range view.Workflow.Spec.Templates {
		location := wrapperLocation{template, template.Name, fmt.Sprintf("spec.templates[%q]", template.Name)}
		checkTemplateWrappers(t, location, view.Plan)
	}
}

type wrapperLocation struct {
	template  wf.Template
	key, path string
}

func checkTemplateWrappers(t *testing.T, location wrapperLocation, plan admissioncontract.Plan) {
	t.Helper()
	main := location.template.Container
	if location.template.Script != nil {
		main = &location.template.Script.Container
	}
	if main != nil && strings.Contains(strings.Join(main.Command, " "), "oberth-hold") != templateArmed(plan, location.key) {
		t.Fatal("hold wrapper disagrees with final armed plan", location.key)
	}
	for _, child := range wrapperChildren(location) {
		checkTemplateWrappers(t, child, plan)
	}
}

func wrapperChildren(location wrapperLocation) []wrapperLocation {
	children := []wrapperLocation{}
	for i, group := range location.template.Steps {
		for _, step := range group.Steps {
			if step.Inline != nil {
				key := fmt.Sprintf("%s.steps[%d][%q]", location.path, i, step.Name)
				children = append(children, wrapperLocation{*step.Inline, key, key + ".inline"})
			}
		}
	}
	if location.template.DAG != nil {
		for _, task := range location.template.DAG.Tasks {
			if task.Inline != nil {
				key := location.path + ".dag.tasks[" + task.Name + "]"
				children = append(children, wrapperLocation{*task.Inline, key, key + ".inline"})
			}
		}
	}
	return children
}

func checkSecretProducerArming(t *testing.T, plan admissioncontract.Plan) {
	t.Helper()
	for _, entry := range plan.Entries {
		secret := entry.Name == "policy" || entry.Name == "archive" || entry.Name == "verify"
		if (secret && entry.Name != "policy") == entry.HoldArmed || secret != entry.SecretRoute {
			t.Fatal("secret lineage or independent safe branch armed incorrectly", entry)
		}
		if secret && entry.Name != "policy" && entry.HoldRefusal != "input from a secret step" {
			t.Fatal("secret producer lost its typed refusal", entry)
		}
	}
}

func templateArmed(plan admissioncontract.Plan, name string) bool {
	for _, entry := range plan.Entries {
		if entry.Template == name && entry.HoldArmed {
			return true
		}
	}
	return false
}
