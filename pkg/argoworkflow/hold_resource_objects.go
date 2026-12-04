package argoworkflow

import (
	"encoding/json"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

type holdResourceObject struct {
	version, kind, namespace, name string
}

func (o holdResourceObject) taintSlot() slot {
	identity, _ := json.Marshal([]string{o.version, o.kind, o.namespace, o.name})
	return slot{nil, "object:" + string(identity)}
}

// Resource outputs read the whole object's provenance, regardless of which
// field an extractor selects. Encodings and metadata are also data channels.
func (f *holdArtifactFlow) resourceObjects(g *graph) {
	f.persistedObjects = map[slot]bool{}
	objects := map[holdResourceObject]bool{}
	for _, n := range g.nodes {
		r := n.template.Resource
		if r == nil {
			continue
		}
		identity, generated := holdObjectIdentity(r, g.request.IdentityRequest.Namespace)
		if identity.name == "" {
			if outputs, _ := holdResourceOutputs(n.template); outputs {
				f.add(slot{n, "use"}, "origin unknown")
			}
			continue
		}
		objects[identity] = objects[identity] || generated
		object := identity.taintSlot()
		f.persistedObjects[object] = !strings.Contains(identity.name, "{{workflow.name}}") && !strings.Contains(identity.name, "{{workflow.uid}}")
		if slices.Contains([]string{"create", "apply", "patch", "replace"}, r.Action) {
			f.values(n, object, r.Manifest)
			f.link(slot{n, "use"}, object)
		}
		if holdHasOutputs(n.template) {
			f.link(object, slot{n, "use"})
		}
	}
	f.linkGeneratedObjects(objects)
}

func (f *holdArtifactFlow) linkGeneratedObjects(objects map[holdResourceObject]bool) {
	// A generated name can also be read by its eventual literal name. Keep
	// matching prefixes connected rather than certifying an untracked alias.
	for from, generated := range objects {
		if !generated {
			continue
		}
		for to := range objects {
			if from != to && from.version == to.version && from.kind == to.kind && from.namespace == to.namespace && strings.HasPrefix(to.name, from.name) {
				f.link(from.taintSlot(), to.taintSlot())
			}
		}
	}
}

func holdObjectIdentity(r *wf.ResourceTemplate, namespace string) (holdResourceObject, bool) {
	raw, err := oneDocument([]byte(r.Manifest))
	var object map[string]any
	if err != nil || json.Unmarshal(raw, &object) != nil {
		return holdResourceObject{}, false
	}
	meta, _ := object["metadata"].(map[string]any)
	name := stringField(meta, "name")
	generated := name == ""
	if generated {
		name = stringField(meta, "generateName")
	}
	if name == "" {
		return holdResourceObject{}, false
	}
	space := stringField(meta, "namespace")
	if space == "" || space == "{{workflow.namespace}}" {
		space = namespace
	}
	return holdResourceObject{stringField(object, "apiVersion"), stringField(object, "kind"), space, name}, generated
}
