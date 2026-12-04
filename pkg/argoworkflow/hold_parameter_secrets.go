package argoworkflow

import (
	"encoding/json"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

func (f *holdArtifactFlow) link(from, to slot) {
	f.links[from] = append(f.links[from], to)
}

func (f *holdArtifactFlow) globalParameters(g *graph) {
	for _, n := range g.nodes {
		for _, p := range n.template.Outputs.Parameters {
			f.dynamicGlobals = f.dynamicGlobals || p.GlobalName != "" && !literal(p.GlobalName)
			if literal(p.GlobalName) {
				name := "workflow.outputs.parameters." + p.GlobalName
				f.globals[name] = true
				f.link(slot{n, "param-out:" + p.Name}, slot{nil, name})
			}
		}
	}
	for _, p := range g.workflow.Spec.Arguments.Parameters {
		f.globals["workflow.parameters."+p.Name] = true
	}
	for _, p := range g.workflow.Spec.Arguments.Parameters {
		f.values(nil, slot{nil, "workflow.parameters." + p.Name}, p)
	}
}

func (f *holdArtifactFlow) parameters(n *node) {
	for _, p := range n.template.Inputs.Parameters {
		f.values(n, slot{n, "param-in:" + p.Name}, p)
	}
	for _, p := range n.template.Outputs.Parameters {
		f.values(n, slot{n, "param-out:" + p.Name}, p)
	}
	// Calls are evaluated in the caller's scope; their argument edges are wired
	// separately. Scan every other field, including env, args, scripts and paths.
	body := *n.template
	body.Inputs.Parameters, body.Outputs.Parameters = nil, nil
	body.Steps, body.DAG = nil, nil
	f.values(n, slot{n, "use"}, body)
}

func (f *holdArtifactFlow) parameterArguments(parent *node, c *call) {
	for _, p := range c.arguments.Parameters {
		f.values(parent, slot{c.target, "param-in:" + p.Name}, p)
	}
}

func (f *holdArtifactFlow) values(parent *node, to slot, value any) {
	raw, err := json.Marshal(value)
	if err != nil {
		f.add(to, "origin unknown")
		return
	}
	walkStrings(raw, func(path, value string) string {
		if (path == "expression" || strings.HasSuffix(path, ".expression") || strings.HasSuffix(path, ".fromExpression")) && value != "" {
			f.expression(to, value)
		}
		for _, tag := range holdTemplateTag.FindAllString(value, -1) {
			f.parameterReference(parent, to, strings.TrimSpace(tag[2:len(tag)-2]))
		}
		return value
	})
}

func (f *holdArtifactFlow) parameterReference(parent *node, to slot, reference string) {
	parts := strings.Split(reference, ".")
	switch {
	case strings.HasPrefix(reference, "="):
		// Admission permits this exact resource-manifest encoding. Base64
		// preserves the named input's provenance, including secret taint.
		if match := resourceEncodedInput.FindStringSubmatch("{{" + reference + "}}"); parent != nil && parent.template.Resource != nil && match != nil {
			f.inputParameterReference(parent, to, []string{"inputs", "parameters", match[1]})
			return
		}
		// Computed and indexed references need not expose a statically named
		// producer. Refuse rather than certify an expression's data origin.
		f.expression(to, strings.TrimPrefix(reference, "="))
	case parts[0] == "workflow":
		f.globalReference(to, reference)
	case parts[0] == "inputs":
		f.inputParameterReference(parent, to, parts)
	case parts[0] == "tasks" || parts[0] == "steps":
		f.outputReference(parent, to, parts)
	case strings.ContainsAny(reference, "[]"):
		f.add(to, "origin unknown")
	}
}

func (f *holdArtifactFlow) globalReference(to slot, reference string) {
	if reference == "workflow.parameters" {
		for name := range f.globals {
			if strings.HasPrefix(name, "workflow.parameters.") {
				f.link(slot{nil, name}, to)
			}
		}
		return
	}
	if f.dynamicGlobals && strings.HasPrefix(reference, "workflow.outputs.parameters.") {
		f.add(to, "origin unknown")
	} else if f.globals[reference] {
		f.link(slot{nil, reference}, to)
	} else if reference == "workflow.outputs.parameters" || strings.HasPrefix(reference, "workflow.outputs.parameters.") {
		f.add(to, "origin unknown")
	}
}

func (f *holdArtifactFlow) inputParameterReference(parent *node, to slot, parts []string) {
	if len(parts) < 2 || parts[1] != "parameters" {
		return
	}
	if parent == nil {
		f.add(to, "origin unknown")
	} else if len(parts) == 2 {
		for _, p := range parent.template.Inputs.Parameters {
			f.link(slot{parent, "param-in:" + p.Name}, to)
		}
	} else if len(parts) == 3 && parent.template.Inputs.GetParameterByName(parts[2]) != nil {
		f.link(slot{parent, "param-in:" + parts[2]}, to)
	} else {
		f.add(to, "origin unknown")
	}
}

func (f *holdArtifactFlow) expression(to slot, value string) {
	tree, err := parser.Parse(value)
	if err != nil {
		f.add(to, "origin unknown")
		return
	}
	visitor := holdDataReferences{}
	ast.Walk(&tree.Node, &visitor)
	if visitor.found {
		f.add(to, "origin unknown")
	}
}

type holdDataReferences struct{ found bool }

func (v *holdDataReferences) Visit(node *ast.Node) {
	if identifier, ok := (*node).(*ast.IdentifierNode); ok {
		v.found = v.found || slices.Contains([]string{"$env", "inputs", "outputs", "tasks", "steps", "workflow"}, identifier.Value)
	}
}

func (f *holdArtifactFlow) outputReference(parent *node, to slot, parts []string) {
	if len(parts) < 4 || parts[2] != "outputs" {
		return
	}
	if n := holdOutputNode(parent, parts[1]); n != nil {
		if len(parts) == 4 && parts[3] == "result" {
			f.link(slot{n, "result"}, to)
			return
		}
		if len(parts) == 5 && parts[3] == "parameters" && slices.ContainsFunc(n.template.Outputs.Parameters, func(p wf.Parameter) bool { return p.Name == parts[4] }) {
			f.link(slot{n, "param-out:" + parts[4]}, to)
			return
		}
	}
	if parts[3] == "parameters" || parts[3] == "result" {
		f.add(to, "origin unknown")
	}
}

func holdOutputNode(parent *node, name string) *node {
	if parent != nil {
		for _, c := range parent.calls {
			if c.name == name && !c.dynamic {
				return c.target
			}
		}
	}
	return nil
}
