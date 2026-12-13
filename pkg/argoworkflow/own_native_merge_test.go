package argoworkflow

import (
	"encoding/json"
	"os"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

// Argo decodes merged template defaults over the authored template. A list
// element keeps fields that the merged element at its index omits: a read-only
// mount can make an inherited writable mount read-only.
func TestOwnWorkflowsSurviveNativeDefaultsDecode(t *testing.T) {
	for _, name := range []string{"build", "release", "walk-vm"} {
		body, err := os.ReadFile("../../.oberth/" + name + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		w, err := Decode(body)
		if err != nil {
			t.Fatal(err)
		}
		for i := range w.Spec.Templates {
			checkNativeDefaultsDecode(t, name, w.Spec.TemplateDefaults, w.Spec.Templates[i].DeepCopy())
		}
	}
}

func checkNativeDefaultsDecode(t *testing.T, file string, base, authored *wf.Template) {
	t.Helper()
	want, err := defaults.Template(base, authored)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(merged, authored); err != nil {
		t.Fatal(err)
	}
	native, err := json.Marshal(authored)
	if err != nil {
		t.Fatal(err)
	}
	if string(merged) != string(native) {
		t.Errorf("%s/%s: list order leaks authored fields into defaults; name inherited mounts in order\nwant %s\ngot  %s", file, want.Name, merged, native)
	}
}
