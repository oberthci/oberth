package argoworkflow

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func (f *holdArtifactFlow) sharedVolumes(g *graph) {
	order := g.holdVolumeOrder()
	f.order, f.volumeLinks = order, map[slot][]slot{}
	for _, mounts := range g.holdVolumeUsers(order) {
		f.linkSharedVolume(mounts)
	}
}

func (g *graph) holdVolumeUsers(order *holdVolumeOrdering) map[string]map[*node]bool {
	volumes := map[string]map[*node]bool{}
	for _, n := range g.nodes {
		if !order.reachable[n] {
			continue
		}
		for identity, writable := range g.holdSharedMounts(n.template) {
			if volumes[identity] == nil {
				volumes[identity] = map[*node]bool{}
			}
			volumes[identity][n] = writable
		}
	}
	return volumes
}

func (f *holdArtifactFlow) linkSharedVolume(mounts map[*node]bool) {
	for producer, writable := range mounts {
		if !writable {
			continue
		}
		for consumer := range mounts {
			// A hold in an ancestor prevents the writer from starting. All
			// other readers can expose persisted bytes, even read-only ones.
			if !f.order.before(consumer, producer) {
				from := slot{producer, "use"}
				f.volumeLinks[from] = append(f.volumeLinks[from], slot{consumer, "use"})
			}
		}
	}
}

func (g *graph) holdSharedMounts(t *wf.Template) map[string]bool {
	shared := map[string]core.Volume{}
	for _, claim := range g.workflow.Spec.VolumeClaimTemplates {
		shared[claim.Name] = core.Volume{Name: claim.Name}
	}
	for _, v := range g.workflow.Spec.Volumes {
		shared[v.Name] = v
	}
	for _, v := range t.Volumes {
		shared[v.Name] = v
	}
	mounts := map[string]bool{}
	for name, writable := range holdMountedVolumes(t) {
		v, ok := shared[name]
		identity := "claim-template:" + name
		if v.PersistentVolumeClaim != nil {
			identity = "pvc:" + v.PersistentVolumeClaim.ClaimName
			writable = writable && !v.PersistentVolumeClaim.ReadOnly
		} else if !ok || v.VolumeSource != (core.VolumeSource{}) {
			continue // Only PVCs and claim templates share writable Pod storage.
		}
		mounts[identity] = mounts[identity] || writable
	}
	return mounts
}

// The value records whether any container can write, including init containers
// that can leave secret bytes behind. Volume devices have no read-only mode.
func holdMountedVolumes(t *wf.Template) map[string]bool {
	mounted := map[string]bool{}
	for _, c := range containers(t) {
		for _, m := range c.container.VolumeMounts {
			mounted[m.Name] = mounted[m.Name] || !m.ReadOnly
		}
		for _, d := range c.container.VolumeDevices {
			mounted[d.Name] = true
		}
	}
	if t.ContainerSet != nil {
		for _, m := range t.ContainerSet.VolumeMounts {
			mounted[m.Name] = mounted[m.Name] || !m.ReadOnly
		}
	}
	return mounted
}
