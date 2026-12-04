package argoworkflow

import (
	"path"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/sourcecontract"
	core "k8s.io/api/core/v1"
)

// Storage locations are not replayed: Argo finishes downloading inputs before
// main starts, and the helper reruns main in that same Pod. Only the main source
// tree may be edited; all other inputs need isolated, read-only native mounts.
func (g *graph) holdArtifactRefusal(n *node) string {
	for _, a := range n.template.Inputs.Artifacts {
		origins := g.inventory.all[slot{n, a.Name}]
		reason := ""
		switch {
		case g.holdOrigins[slot{n, "in:" + a.Name}] != "":
			reason = g.holdOrigins[slot{n, "in:" + a.Name}]
		case len(origins) == 0:
			reason = "origin unknown"
		case a.Path == "/work/src" && allSourceOrigins(origins):
			continue
		default:
			reason = holdInputRefusal(n.template, a)
		}
		if reason != "" {
			return "input " + a.Name + ": " + reason
		}
	}
	return ""
}

func allSourceOrigins(origins map[sourcecontract.Descriptor]bool) bool {
	for d := range origins {
		if !d.Kind.Valid() {
			return false
		}
	}
	return len(origins) > 0
}

func holdInputRefusal(t *wf.Template, a wf.Artifact) string {
	switch {
	case a.Optional:
		// Argo omits absent optional mounts; a static patch would invent an invalid one.
		return "optional mount"
	case !path.IsAbs(a.Path) || path.Clean(a.Path) != a.Path || strings.ContainsAny(a.Path, "{}"):
		return "path unresolved"
	case overlaps(a.Path, "/work/src"):
		return "source overlap"
	case overlaps(a.Path, "/oberth-hold"):
		return "helper overlap"
	}
	if reason := holdInputMountRefusal(t, a); reason != "" {
		return reason
	}
	for _, output := range holdOutputPaths(t) {
		resolved, ok := holdOutputPath(output, holdWorkingDir(t))
		if !ok || overlaps(a.Path, resolved) {
			return "output overlap"
		}
	}
	return ""
}

func holdInputMountRefusal(t *wf.Template, a wf.Artifact) string {
	for _, other := range t.Inputs.Artifacts {
		if other.Name != a.Name && overlaps(a.Path, other.Path) {
			return "input overlap"
		}
	}
	for _, c := range containers(t) {
		if holdCanRemount(c.container.SecurityContext) {
			return "can remount"
		}
		for _, m := range c.container.VolumeMounts {
			if overlaps(a.Path, m.MountPath) {
				return "mutable volume"
			}
		}
	}
	if slices.ContainsFunc(append(slices.Clone(t.InitContainers), t.Sidecars...), func(c wf.UserContainer) bool {
		return c.MirrorVolumeMounts != nil && *c.MirrorVolumeMounts
	}) {
		return "writable mirror"
	}
	return ""
}

func holdWorkingDir(t *wf.Template) string {
	if t.Container != nil {
		return t.Container.WorkingDir
	}
	if t.Script != nil {
		return t.Script.WorkingDir
	}
	return ""
}

func holdCanRemount(s *core.SecurityContext) bool {
	if s == nil || s.Capabilities == nil {
		return false
	}
	return slices.Contains(s.Capabilities.Add, "ALL") || slices.Contains(s.Capabilities.Add, "SYS_ADMIN")
}
