package argoworkflow

import (
	"maps"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

type holdSharedVolume struct {
	name   string
	perRun bool
}

type holdVolumeLink struct {
	to     slot
	perRun bool
}

func (f *holdArtifactFlow) persistedOrigins() {
	// Find every possible secret writer, including relays that run later in
	// this run. Their named PVCs may already contain bytes from an earlier run.
	flow := *f
	flow.reasons, flow.events, flow.target = maps.Clone(f.reasons), slices.Clone(f.events), nil
	flow.propagate()
	for object, persisted := range f.persistedObjects {
		if persisted {
			f.add(object, flow.reasons[object])
		}
	}
	for from, links := range f.volumeLinks {
		for _, link := range links {
			if !link.perRun {
				f.add(link.to, flow.reasons[from])
			}
		}
	}
}

func (f *holdArtifactFlow) sharedVolumes(g *graph) {
	order := g.holdVolumeOrder()
	f.order, f.volumeLinks = order, map[slot][]holdVolumeLink{}
	for identity, mounts := range g.holdVolumeUsers(order) {
		f.linkSharedVolume(mounts, identity.perRun)
	}
}

func (g *graph) holdVolumeUsers(order *holdVolumeOrdering) map[holdSharedVolume]map[*node]bool {
	volumes := map[holdSharedVolume]map[*node]bool{}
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

func (f *holdArtifactFlow) linkSharedVolume(mounts map[*node]bool, perRun bool) {
	for producer, writable := range mounts {
		if !writable {
			continue
		}
		for consumer := range mounts {
			// Only per-run claims have a safe ancestor window. Named PVCs
			// can retain secret bytes from previous or concurrent runs.
			if !perRun || !f.order.before(consumer, producer) {
				from := slot{producer, "use"}
				// An explicit account can write credential-derived bytes to a
				// volume even when it declares no output parameters/artifacts.
				if producer.template.ServiceAccountName != "" {
					from = slot{producer, "volume-writer"}
					f.add(from, holdSecretProducer)
				}
				f.volumeLinks[from] = append(f.volumeLinks[from], holdVolumeLink{slot{consumer, "use"}, perRun})
			}
		}
	}
}

func (g *graph) holdSharedMounts(t *wf.Template) map[holdSharedVolume]bool {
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
	mounts := map[holdSharedVolume]bool{}
	for name, writable := range holdMountedVolumes(t) {
		v, ok := shared[name]
		identity := holdSharedVolume{name: name, perRun: true}
		if v.PersistentVolumeClaim != nil {
			identity = holdSharedVolume{name: v.PersistentVolumeClaim.ClaimName}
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
