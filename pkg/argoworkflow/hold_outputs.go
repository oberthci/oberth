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
	for _, output := range holdOutputPaths(t) {
		v, ok := holdOutputPath(output, main.WorkingDir)
		if !ok {
			return "unresolved"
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

func holdOutputPaths(t *wf.Template) []string {
	var paths []string
	for _, p := range t.Outputs.Parameters {
		if p.ValueFrom != nil && p.ValueFrom.Path != "" {
			paths = append(paths, p.ValueFrom.Path)
		}
	}
	for _, a := range t.Outputs.Artifacts {
		paths = append(paths, a.Path)
	}
	return paths
}

func holdOutputPath(value, workdir string) (string, bool) {
	if value == "" || strings.Contains(value, "{{") {
		return "", false
	}
	if !path.IsAbs(value) {
		if !path.IsAbs(workdir) || strings.Contains(workdir, "{{") {
			return "", false
		}
		value = path.Join(workdir, value)
	}
	return path.Clean(value), true
}
