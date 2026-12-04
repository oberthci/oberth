package argoworkflow

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

const (
	holdSecretProducer admissioncontract.HoldRefusal = "input from a secret step"
	holdUnknownOrigin  admissioncontract.HoldRefusal = "input origin unknown"
)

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
	reasons          map[slot]admissioncontract.HoldRefusal
	links            map[slot][]slot
	events           []slot
	globals          map[string]bool
	dynamicGlobals   bool
	persistedObjects map[slot]bool
	volumeLinks      map[slot][]holdVolumeLink
	order            *holdVolumeOrdering
	target           *node
}

func (f *holdArtifactFlow) add(s slot, reason admissioncontract.HoldRefusal) {
	current := f.reasons[s]
	if reason != "" && (current == "" || current == "origin unknown" && reason != current || reason == "reads a secret" && current != reason) {
		f.reasons[s] = reason
		f.events = append(f.events, s)
	}
}

// Resolve credential intent through artifacts, parameters, results and shared
// volumes before native rewriting. Inputs and runtime values taint every output
// of a producer, so mixed channels and nested output aliases share one fixpoint.
func (g *graph) holdArtifactOrigins() map[slot]admissioncontract.HoldRefusal {
	f := holdArtifactFlow{reasons: map[slot]admissioncontract.HoldRefusal{}, links: map[slot][]slot{}, globals: map[string]bool{}}
	f.globalParameters(g)
	for _, n := range g.nodes {
		if g.holdSecretIntent(n) {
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
		f.parameters(n)
		for _, c := range edges(n) {
			f.call(n, c)
		}
	}
	for _, c := range g.roots {
		root := *c
		if c.path == "spec.entrypoint" {
			root.arguments = g.workflow.Spec.Arguments
		}
		f.call(nil, &root)
	}
	f.resourceObjects(g)
	f.sharedVolumes(g)
	return f.origins(g)
}

func (f *holdArtifactFlow) origins(g *graph) map[slot]admissioncontract.HoldRefusal {
	if len(f.volumeLinks) == 0 {
		f.propagate()
		return f.reasons
	}
	f.persistedOrigins()
	origins := map[slot]admissioncontract.HoldRefusal{}
	for _, n := range g.nodes {
		flow := *f
		flow.reasons, flow.events, flow.target = maps.Clone(f.reasons), slices.Clone(f.events), n
		flow.propagate()
		for s, reason := range flow.reasons {
			if s.node == n {
				origins[s] = reason
			}
		}
	}
	return origins
}

func (f *holdArtifactFlow) propagate() {
	for i := 0; i < len(f.events); i++ {
		from := f.events[i]
		for _, to := range f.links[from] {
			reason := f.reasons[from]
			if f.persistedObjects[to] {
				// A named object may retain bytes from another run. Its
				// current writer cannot certify the stored data's origin.
				reason = "origin unknown"
			}
			f.add(to, reason)
		}
		// A future writer cannot seed a per-run claim in the target's time
		// window, even through a concurrent relay. Named PVCs can already
		// contain its bytes from another run, so ordering never exempts them.
		for _, link := range f.volumeLinks[from] {
			if !link.perRun || !f.order.before(f.target, from.node) {
				f.add(link.to, f.reasons[from])
			}
		}
		if strings.HasPrefix(from.name, "in:") || strings.HasPrefix(from.name, "param-in:") || from.name == "use" {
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
	f.add(slot{n, "use"}, reason)
	for _, a := range n.template.Outputs.Artifacts {
		f.add(slot{n, "out:" + a.Name}, reason)
	}
	for _, p := range n.template.Outputs.Parameters {
		f.add(slot{n, "param-out:" + p.Name}, reason)
	}
	f.add(slot{n, "result"}, reason)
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
	for _, declared := range c.target.template.Inputs.Artifacts {
		a := declared
		context := c.target
		if argument := c.arguments.Artifacts.GetArtifactByName(a.Name); argument != nil {
			a = *argument
			context = parent
		}
		f.declare(c.target, a, "in:")
		f.inputArtifact(context, slot{c.target, "in:" + a.Name}, a)
	}
	f.parameterArguments(parent, c)
}

func (f *holdArtifactFlow) inputArtifact(parent *node, to slot, a wf.Artifact) {
	if a.From != "" && !a.HasLocation() {
		f.forward(parent, to, a.From)
		return
	}
	if _, ok := descriptor(a); ok {
		return // Admission validates and binds these source inputs.
	}
	if a.Raw != nil && a.From == "" && a.FromExpression == "" && reflect.DeepEqual(a.ArtifactLocation, wf.ArtifactLocation{Raw: a.Raw, ArchiveLogs: a.ArchiveLogs}) {
		f.values(parent, to, a.Raw)
		return // Literal raw bytes cannot alias a producer's stored output.
	}
	// A key, repository default, or workflow global can name a secret output
	// without a producer edge. Storage credentials alone do not prove origin.
	f.add(to, "origin unknown")
}

func (f *holdArtifactFlow) forward(parent *node, to slot, from string) {
	if name := inputReference(from); parent != nil && name != "" {
		if parent.template.Inputs.Artifacts.GetArtifactByName(name) != nil {
			f.links[slot{parent, "in:" + name}] = append(f.links[slot{parent, "in:" + name}], to)
			return
		}
	}
	ref := strings.Split(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(from), "{{"), "}}")), ".")
	if len(ref) == 5 && (ref[0] == "steps" || ref[0] == "tasks") && ref[2] == "outputs" && ref[3] == "artifacts" {
		if n := holdOutputNode(parent, ref[1]); n != nil && n.template.Outputs.Artifacts.GetArtifactByName(ref[4]) != nil {
			f.link(slot{n, "out:" + ref[4]}, to)
			return
		}
	}
	f.add(to, "origin unknown")
}

func (g *graph) holdInputSecret(n *node) bool {
	if g.holdOrigins[slot{n, "use"}] == holdSecretProducer {
		return true
	}
	for _, a := range n.template.Inputs.Artifacts {
		if reason := g.holdOrigins[slot{n, "in:" + a.Name}]; reason == "reads a secret" || reason == holdSecretProducer {
			return true
		}
	}
	return false
}
