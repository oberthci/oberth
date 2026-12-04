package argoworkflow

import (
	"reflect"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

const holdSecretProducer admissioncontract.HoldRefusal = "input from a secret step"

// Match admission's selector inventory, including nested HTTP authentication and
// storage encryption keys. A granted artifact credential still prevents holds.
func holdSecretSelector(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		return !v.IsNil() && holdSecretSelector(v.Elem())
	case reflect.Struct:
		if clusterReferenceKind(v.Type()) == "cluster-secret" {
			return true
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() && holdSecretSelector(v.Field(i)) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if holdSecretSelector(v.Index(i)) {
				return true
			}
		}
	}
	return false
}

func holdArtifactSecrets(t *wf.Template) bool {
	return holdSecretSelector(reflect.ValueOf(t.Inputs.Artifacts)) ||
		holdSecretSelector(reflect.ValueOf(t.Outputs.Artifacts)) ||
		holdSecretSelector(reflect.ValueOf(t.ArchiveLocation))
}

type holdArtifactFlow struct {
	reasons map[slot]admissioncontract.HoldRefusal
	links   map[slot][]slot
	events  []slot
}

func (f *holdArtifactFlow) add(s slot, reason admissioncontract.HoldRefusal) {
	current := f.reasons[s]
	if reason != "" && (current == "" || current == "origin unknown" && reason != current || reason == "reads a secret" && current != reason) {
		f.reasons[s] = reason
		f.events = append(f.events, s)
	}
}

// Argo forwards storage locations (and their selectors) through artifact
// arguments and output aliases. A producer's credential intent also taints all
// its outputs, including new artifacts generated from tainted inputs. Resolve
// that transitive intent before native rewriting.
func (g *graph) holdArtifactOrigins() map[slot]admissioncontract.HoldRefusal {
	f := holdArtifactFlow{reasons: map[slot]admissioncontract.HoldRefusal{}, links: map[slot][]slot{}}
	for _, n := range g.nodes {
		if g.nodeUsesCredentials(n) || holdReadsSecret(n.template, g.workflow.Spec.Volumes) {
			f.produce(n, holdSecretProducer)
		}
		for _, a := range n.template.Inputs.Artifacts {
			f.declare(n, a, "in:")
		}
		for _, a := range n.template.Outputs.Artifacts {
			f.declare(n, a, "out:")
			if a.From != "" {
				f.forward(n, slot{n, "out:" + a.Name}, a.From)
			}
			if a.FromExpression != "" {
				f.add(slot{n, "out:" + a.Name}, "origin unknown")
			}
		}
		for _, c := range edges(n) {
			f.call(n, c)
		}
	}
	for _, c := range g.roots {
		f.call(nil, c)
	}
	f.propagate()
	return f.reasons
}

func (f *holdArtifactFlow) propagate() {
	for i := 0; i < len(f.events); i++ {
		from := f.events[i]
		for _, to := range f.links[from] {
			f.add(to, f.reasons[from])
		}
		if strings.HasPrefix(from.name, "in:") {
			reason := holdSecretProducer
			if f.reasons[from] == "origin unknown" {
				// An unresolved input may also carry secret-derived content.
				reason = "origin unknown"
			}
			f.produce(from.node, reason)
		}
	}
}

func (f *holdArtifactFlow) produce(n *node, reason admissioncontract.HoldRefusal) {
	for _, a := range n.template.Outputs.Artifacts {
		f.add(slot{n, "out:" + a.Name}, reason)
	}
}

func (f *holdArtifactFlow) declare(n *node, a wf.Artifact, prefix string) {
	if holdSecretSelector(reflect.ValueOf(a.ArtifactLocation)) ||
		!a.HasLocation() && holdSecretSelector(reflect.ValueOf(n.template.ArchiveLocation)) {
		f.add(slot{n, prefix + a.Name}, "reads a secret")
	}
}

func (f *holdArtifactFlow) call(parent *node, c *call) {
	if c.target == nil {
		return
	}
	for _, a := range c.arguments.Artifacts {
		f.declare(c.target, a, "in:")
		if !a.HasLocation() {
			f.forward(parent, slot{c.target, "in:" + a.Name}, a.From)
		}
	}
}

func (f *holdArtifactFlow) forward(parent *node, to slot, from string) {
	if name := inputReference(from); parent != nil && name != "" {
		f.links[slot{parent, "in:" + name}] = append(f.links[slot{parent, "in:" + name}], to)
		return
	}
	ref := strings.Split(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(from), "{{"), "}}")), ".")
	if parent != nil && len(ref) == 5 && (ref[0] == "steps" || ref[0] == "tasks") && ref[2] == "outputs" && ref[3] == "artifacts" {
		for _, c := range parent.calls {
			if c.name == ref[1] && c.target != nil {
				source := slot{c.target, "out:" + ref[4]}
				f.links[source] = append(f.links[source], to)
				return
			}
		}
	}
	f.add(to, "origin unknown")
}

func (g *graph) holdInputSecret(n *node) bool {
	for _, a := range n.template.Inputs.Artifacts {
		if reason := g.holdOrigins[slot{n, "in:" + a.Name}]; reason == "reads a secret" || reason == holdSecretProducer {
			return true
		}
	}
	return false
}
