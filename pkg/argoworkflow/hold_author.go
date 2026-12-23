package argoworkflow

import "maps"

// RepairAnnotation declares a template that needs a committed fix.
const RepairAnnotation = "oberth.ci/repair"

func (g *graph) templateMetadata(n *node) {
	metadata := n.template.Metadata
	metadata.Annotations = maps.Clone(metadata.Annotations)
	if !n.isDefault {
		delete(metadata.Annotations, SecretPathsAnnotation)
	}
	if value, ok := metadata.Annotations[RepairAnnotation]; ok {
		switch {
		case n.isDefault || !leaf(n.template):
			g.refuse(n.path+`.metadata.annotations["`+RepairAnnotation+`"]`, "repair_placement")
		case value != "commit":
			g.refuse(n.path+".metadata.annotations["+RepairAnnotation+"]", "repair")
		}
		delete(metadata.Annotations, RepairAnnotation)
	}
	g.podMetadata(&metadata, n.path+".metadata")
}
