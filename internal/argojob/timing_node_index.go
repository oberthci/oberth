package argojob

import (
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	"reflect"
	"slices"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// Only retained attempts own these bounded links. Duplicate observations keep
// their watermark in memory without moving a durable trustworthy endpoint.
type timingNodeLink struct {
	references      int
	fingerprint     [32]byte
	epoch, sequence uint64
	current         bool
}

// The registry mutex protects rows and their reverse Node links. Counts retain
// a link until the last retained step using that Node has been replaced.
func (t *timingOwner) setRow(path string, value stepmodel.NativeTiming) {
	r := t.owner.timings
	if r.owners[t.binding.Workflow.Name] != t {
		t.steps[path] = value
		return
	}
	previous, next := timingNodes(t.steps[path]), timingNodes(value)
	for _, name := range previous {
		if !slices.Contains(next, name) {
			t.nodes[name].references--
			if t.nodes[name].references == 0 {
				delete(t.nodes, name)
				r.removeNodeLink(name, t)
			}
		}
	}
	for _, name := range next {
		if slices.Contains(previous, name) {
			if !reflect.DeepEqual(nodeAttempts(t.steps[path], name), nodeAttempts(value, name)) {
				t.nodes[name].current = false
			}
			continue
		}
		if t.nodes == nil {
			t.nodes = map[string]*timingNodeLink{}
		}
		if t.nodes[name] == nil {
			t.nodes[name] = &timingNodeLink{}
		}
		t.nodes[name].references++
		t.nodes[name].current = false
		if r.nodes[name] == nil {
			r.nodes[name] = map[*timingOwner]struct{}{}
		}
		r.nodes[name][t] = struct{}{}
	}
	t.steps[path] = value
}

func timingNodes(value stepmodel.NativeTiming) []string {
	var names []string
	for _, a := range value.Attempts {
		if a.Evicted && a.AssignedNode != "" && a.ControllerFinished != nil && !slices.Contains(names, a.AssignedNode) {
			names = append(names, a.AssignedNode)
		}
	}
	return names
}

func (r *timingRegistry) removeNodeLink(name string, owner *timingOwner) {
	delete(r.nodes[name], owner)
	if len(r.nodes[name]) == 0 {
		delete(r.nodes, name)
	}
}

func (r *timingRegistry) removeNodeOwner(owner *timingOwner) {
	for name := range owner.nodes {
		r.removeNodeLink(name, owner)
	}
	owner.nodes = nil
}

// Only facts used to interpret Node pressure invalidate its last observation.
// Raw diagnostic text and receipt coverage do not create a new attempt.
func nodeAttempts(value stepmodel.NativeTiming, name string) []stepmodel.NativeAttemptTiming {
	var out []stepmodel.NativeAttemptTiming
	for _, a := range value.Attempts {
		if a.Evicted && a.AssignedNode == name && a.ControllerFinished != nil {
			out = append(out, stepmodel.NativeAttemptTiming{NodeID: a.NodeID, PodUID: a.PodUID, AssignedNode: a.AssignedNode, Evicted: a.Evicted, EvictionResource: a.EvictionResource, ControllerFinished: a.ControllerFinished})
		}
	}
	return out
}

func (t *timingOwner) sameNodeInput(event argowatch.NativeObservation, name string, fingerprint [32]byte, valid bool) bool {
	link := t.nodes[name]
	if link == nil {
		return false
	}
	if event.Sequence != 0 && (event.Epoch < link.epoch || event.Epoch == link.epoch && event.Sequence <= link.sequence) {
		return true
	}
	return valid && link.current && event.Healthy && event.Synced && !event.Deleted && event.Epoch == link.epoch && link.fingerprint == fingerprint
}

func (t *timingOwner) rememberNodeInput(event argowatch.NativeObservation, name string, fingerprint [32]byte, valid bool) {
	link := t.nodes[name]
	if link == nil || event.Epoch < link.epoch || event.Epoch == link.epoch && event.Sequence != 0 && event.Sequence <= link.sequence {
		return
	}
	link.epoch, link.sequence = event.Epoch, event.Sequence
	link.fingerprint, link.current = fingerprint, valid && event.Healthy && event.Synced && !event.Deleted
}

func (r *timingRegistry) receiveNode(event argowatch.NativeObservation, node *core.Node) {
	if len(r.nodes[node.Name]) == 0 {
		return
	}
	fingerprint, err := argowatch.NodeFactsFingerprint(node)
	for owner := range r.nodes[node.Name] {
		if !owner.accepts() || staleTimingObject(owner.workflow, event) {
			continue
		}
		if owner.sameNodeInput(event, node.Name, fingerprint, err == nil) {
			owner.rememberNodeInput(event, node.Name, fingerprint, err == nil)
			owner.advanceTimingInput(event)
			continue
		}
		if owner.nodeObject(event, node) {
			owner.owner.queue.Add(timingQueueKey(owner.binding.Workflow.Name))
		}
		owner.rememberNodeInput(event, node.Name, fingerprint, err == nil)
		owner.advanceTimingInput(event)
	}
}

func (t *timingOwner) invalidateNodeInput(event argowatch.NativeObservation) {
	if event.Source == "node" {
		for _, link := range t.nodes {
			link.current = false
		}
	}
}
