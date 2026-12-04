package argojob

import (
	"encoding/json"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

// Leave native artifact mounts unchanged. The helper records their contents
// only after an authored attempt fails, then checks them before each rerun.
func configureHoldInputs(t *wf.Template, main *core.Container) error {
	inputs := map[string]string{}
	for _, a := range t.Inputs.Artifacts {
		if a.Path != "/work/src" {
			inputs[a.Name] = a.Path
		}
	}
	if len(inputs) == 0 {
		return nil
	}
	raw, err := json.Marshal(inputs)
	if err == nil {
		main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_INPUTS", Value: string(raw)})
	}
	return err
}
