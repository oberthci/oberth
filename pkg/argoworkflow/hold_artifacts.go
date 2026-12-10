package argoworkflow

import (
	"path"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
	core "k8s.io/api/core/v1"
)

// Storage locations are not replayed: Argo finishes downloading inputs before
// main starts, and the helper reruns main in that same Pod. Source edits enter
// the patch; other private input copies must match their hold-start digests
// before resume. Writable shared storage requires patch-only assistance.
func (g *graph) holdArtifactRefusal(n *node) admissioncontract.HoldRefusal {
	// Ordinary init containers have exited before main can hold. Keep only
	// restartable init containers in both artifact and shared-storage checks.
	duringHold := *n.template
	duringHold.InitContainers = slices.DeleteFunc(slices.Clone(n.template.InitContainers), func(c wf.UserContainer) bool {
		return c.RestartPolicy == nil || *c.RestartPolicy != core.ContainerRestartPolicyAlways
	})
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
			continue
		default:
			reason = holdInputRefusal(&duringHold, a)
		}
		if reason != "" {
			return holdArtifactInputReason(a.Name, reason)
		}
	}
	return g.holdStorageRefusal(&duringHold)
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

func holdInputRefusal(t *wf.Template, a wf.Artifact) string {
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
	return ""
}

func (g *graph) holdStorageRefusal(t *wf.Template) admissioncontract.HoldRefusal {
	// Devices have no read-only mount mode, even on a per-run claim.
	for _, c := range containers(t) {
		if len(c.container.VolumeDevices) > 0 {
			return "uses a volume device"
		}
	}
	for volume, writable := range g.holdSharedMounts(t) {
		if writable && !volume.perRun {
			return "shared storage"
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
