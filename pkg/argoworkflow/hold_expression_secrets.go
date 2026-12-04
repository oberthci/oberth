package argoworkflow

import (
	"slices"
	"strings"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

func (f *holdArtifactFlow) expression(parent *node, to slot, value string) {
	tree, err := parser.Parse(value)
	if err != nil {
		f.add(to, "origin unknown")
		return
	}
	visitor := holdDataReferences{inner: map[ast.Node]bool{}}
	ast.Walk(&tree.Node, &visitor)
	resolved := map[*ast.IdentifierNode]bool{}
	for _, member := range visitor.members {
		if visitor.inner[member] {
			continue
		}
		parts, base := holdMemberChain(member)
		if base != nil && holdLiteralReference(parts) {
			resolved[base] = true
			f.parameterReference(parent, to, strings.Join(parts, "."))
		}
	}
	for _, id := range visitor.identifiers {
		if slices.Contains([]string{"$env", "inputs", "outputs", "tasks", "steps", "workflow"}, id.Value) && !resolved[id] {
			f.add(to, "origin unknown")
		}
	}
}

// Only the outermost chain can establish origin. Certifying a literal prefix
// would hide a computed subscript or optional access further along the chain.
func holdMemberChain(member *ast.MemberNode) ([]string, *ast.IdentifierNode) {
	var parts []string
	var n ast.Node = member
	for {
		switch x := n.(type) {
		case *ast.MemberNode:
			property, ok := x.Property.(*ast.StringNode)
			if !ok || x.Optional {
				return nil, nil
			}
			parts = append([]string{property.Value}, parts...)
			n = x.Node
		case *ast.IdentifierNode:
			return append([]string{x.Value}, parts...), x
		default:
			return nil, nil
		}
	}
}

func holdLiteralReference(parts []string) bool {
	switch parts[0] {
	case "workflow", "inputs":
		return len(parts) == 3 && parts[1] == "parameters"
	case "steps", "tasks":
		if len(parts) == 3 {
			return parts[2] == "status"
		}
		if len(parts) < 4 || parts[2] != "outputs" {
			return false
		}
		switch parts[3] {
		case "parameters":
			return len(parts) == 5
		case "result":
			return len(parts) == 4
		}
	}
	return false
}

type holdDataReferences struct {
	members     []*ast.MemberNode
	identifiers []*ast.IdentifierNode
	inner       map[ast.Node]bool
}

func (v *holdDataReferences) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.MemberNode:
		v.members = append(v.members, n)
		v.inner[n.Node] = true
	case *ast.IdentifierNode:
		v.identifiers = append(v.identifiers, n)
	}
}
