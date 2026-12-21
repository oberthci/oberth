package argoworkflow

// RepairAnnotation declares a template that needs a committed fix.
const RepairAnnotation = "oberth.ci/repair"

func (g *graph) templateMetadata(n *node) {
	metadata := n.template.Metadata
	if !n.isDefault {
		metadata.Annotations = withoutSecretPaths(metadata.Annotations)
		if value, ok := metadata.Annotations[RepairAnnotation]; ok && leaf(n.template) {
			if value != "commit" {
				g.refuse(n.path+".metadata.annotations["+RepairAnnotation+"]", "repair")
			}
			delete(metadata.Annotations, RepairAnnotation)
		}
	}
	g.podMetadata(&metadata, n.path+".metadata")
}
