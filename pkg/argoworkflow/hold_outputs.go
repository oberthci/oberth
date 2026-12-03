package argoworkflow

import (
	"encoding/json"
	"path"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

// HoldOutputExcludes freezes source-relative output paths for patch capture.
// "unresolved" prevents capture when a declaration cannot be resolved safely.
func HoldOutputExcludes(t *wf.Template, main *core.Container) string {
	var out []string
	for _, p := range t.Outputs.Parameters {
		if p.ValueFrom == nil || p.ValueFrom.Path == "" {
			continue
		}
		v := p.ValueFrom.Path
		if strings.Contains(v, "{{") {
			return "unresolved"
		}
		if !path.IsAbs(v) {
			if !path.IsAbs(main.WorkingDir) || strings.Contains(main.WorkingDir, "{{") {
				return "unresolved"
			}
			v = path.Join(main.WorkingDir, v)
		}
		v = path.Clean(v)
		if v == "/work/src" {
			return "unresolved"
		}
		if strings.HasPrefix(v, "/work/src/") {
			out = append(out, strings.TrimPrefix(v, "/work/src/"))
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}
