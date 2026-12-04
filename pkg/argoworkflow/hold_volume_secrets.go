package argoworkflow

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func (f *holdArtifactFlow) sharedVolumes(g *graph, n *node) {
	shared := map[string]string{}
	for _, claim := range g.workflow.Spec.VolumeClaimTemplates {
		shared[claim.Name] = "claim-template:" + claim.Name
	}
	for _, v := range g.workflow.Spec.Volumes {
		shared[v.Name] = holdSharedVolume(v, "workflow:"+v.Name)
	}
	for _, v := range n.template.Volumes {
		shared[v.Name] = holdSharedVolume(v, "")
	}
	for name := range holdMountedVolumes(n.template) {
		if identity := shared[name]; identity != "" {
			volume := slot{nil, "volume:" + identity}
			// Even a read-only consumer exposes bytes written by another Pod.
			// Treat all mounts of a secret-bearing step as potential writers;
			// init containers can leave secret data behind before main starts.
			f.link(slot{n, "use"}, volume)
			f.link(volume, slot{n, "use"})
		}
	}
}

func holdSharedVolume(v core.Volume, fallback string) string {
	if v.EmptyDir != nil {
		return "" // Kubernetes allocates a different emptyDir for every Pod.
	}
	if v.PersistentVolumeClaim != nil {
		// Local aliases and templateRefs can mount the same granted claim.
		return "pvc:" + v.PersistentVolumeClaim.ClaimName
	}
	return fallback
}

func holdMountedVolumes(t *wf.Template) map[string]bool {
	mounted := map[string]bool{}
	for _, c := range containers(t) {
		for _, m := range c.container.VolumeMounts {
			mounted[m.Name] = true
		}
		for _, d := range c.container.VolumeDevices {
			mounted[d.Name] = true
		}
	}
	if t.ContainerSet != nil {
		for _, m := range t.ContainerSet.VolumeMounts {
			mounted[m.Name] = true
		}
	}
	return mounted
}
