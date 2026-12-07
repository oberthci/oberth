package argoworkflow

import (
	"path"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
	core "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

// Storage locations are not replayed: Argo finishes downloading inputs before
// main starts, and the helper reruns main in that same Pod. Only the main source
// tree may be edited during a hold; other inputs need isolated native mounts
// and their contents are checked against the start of each hold generation.
func (g *graph) holdArtifactRefusal(n *node) admissioncontract.HoldRefusal {
	var source *wf.Artifact
	for _, a := range n.template.Inputs.Artifacts {
		origins := g.inventory.all[slot{n, a.Name}]
		reason := ""
		switch {
		case g.holdOrigins[slot{n, "in:" + a.Name}] != "":
			if g.holdOrigins[slot{n, "in:" + a.Name}] == holdSecretProducer {
				return holdSecretProducer
			}
			reason = string(g.holdOrigins[slot{n, "in:" + a.Name}])
		case len(origins) == 0:
			reason = "origin unknown"
		case a.Path == "/work/src" && allSourceOrigins(origins):
			source = &a
			continue
		default:
			reason = g.holdInputRefusal(n.template, a)
		}
		if reason != "" {
			return holdArtifactInputReason(a.Name, reason)
		}
	}
	if source != nil {
		if reason := g.holdInputMountRefusal(n.template, *source); reason != "" {
			return holdArtifactInputReason(source.Name, reason)
		}
	}
	return ""
}

func holdArtifactInputReason(name, reason string) admissioncontract.HoldRefusal {
	message := admissioncontract.HoldRefusal("input " + name + ": " + reason)
	if len(message) <= 40 {
		return message
	}
	if reason == "origin unknown" {
		return holdUnknownOrigin
	}
	return "unsafe artifact input"
}

func allSourceOrigins(origins map[sourcecontract.Descriptor]bool) bool {
	for d := range origins {
		if !d.Kind.Valid() {
			return false
		}
	}
	return len(origins) > 0
}

func (g *graph) holdInputRefusal(t *wf.Template, a wf.Artifact) string {
	switch {
	case a.Optional:
		// Digest checks require a materialized input at every declared path.
		return "optional mount"
	case !path.IsAbs(a.Path) || path.Clean(a.Path) != a.Path || strings.ContainsAny(a.Path, "{}"):
		return "path unresolved"
	case overlaps(a.Path, "/work/src"):
		return "source overlap"
	case overlaps(a.Path, "/oberth-hold"):
		return "helper overlap"
	}
	if reason := g.holdInputMountRefusal(t, a); reason != "" {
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

func (g *graph) holdInputMountRefusal(t *wf.Template, a wf.Artifact) string {
	for _, other := range t.Inputs.Artifacts {
		if other.Name != a.Name && overlaps(a.Path, other.Path) {
			return "input overlap"
		}
	}
	// Ordinary init containers exit before main can hold and cannot write after
	// the digest. Restartable init containers are sidecars and can still write.
	duringHold := *t
	duringHold.InitContainers = slices.DeleteFunc(slices.Clone(t.InitContainers), func(c wf.UserContainer) bool {
		return ptr.Deref(c.RestartPolicy, "") != core.ContainerRestartPolicyAlways
	})
	for _, c := range containers(&duringHold) {
		if holdCanRemount(c.container.SecurityContext) {
			return "can remount"
		}
		for _, m := range c.container.VolumeMounts {
			if overlaps(a.Path, m.MountPath) {
				return "mutable volume"
			}
		}
	}
	if slices.ContainsFunc(slices.Concat(duringHold.InitContainers, duringHold.Sidecars), func(c wf.UserContainer) bool {
		return c.MirrorVolumeMounts != nil && *c.MirrorVolumeMounts
	}) {
		// Argo mirrors the main artifact's Pod-private emptyDir. A mirror
		// must not also expose writable storage shared with other Pods, even
		// at another path: it can relay edits to that shared storage.
		for _, writable := range g.holdSharedMounts(&duringHold) {
			if writable {
				return "shared mirror"
			}
		}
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
	return slices.ContainsFunc(s.Capabilities.Add, func(capability core.Capability) bool {
		name := strings.TrimPrefix(strings.ToUpper(string(capability)), "CAP_")
		return name == "SYS_ADMIN" || name == "ALL"
	})
}
