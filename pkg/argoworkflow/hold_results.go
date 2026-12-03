package argoworkflow

import (
	"encoding/json"
	"strings"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

// Include external and inline effective templates. Conservatively refuse every
// held producer when the graph consumes result; its stdout is append-only.
func (g *graph) consumesResult() bool {
	values := []any{g.workflow.Spec}
	for _, n := range g.nodes {
		values = append(values, n.template)
	}
	for _, v := range values {
		b, err := json.Marshal(v)
		if err != nil {
			return true
		}
		consumed := false
		walkStrings(b, func(path, value string) string {
			consumed = consumed || holdValueConsumesResult(path, value)
			return value
		})
		if consumed {
			return true
		}
	}
	return false
}

func holdValueConsumesResult(path, value string) bool {
	if strings.HasSuffix(path, ".expression") || strings.HasSuffix(path, ".fromExpression") {
		return expressionConsumesResult(value)
	}
	for _, tag := range holdTemplateTag.FindAllString(value, -1) {
		expression := strings.TrimSpace(tag[2 : len(tag)-2])
		if expressionConsumesResult(strings.TrimPrefix(expression, "=")) {
			return true
		}
	}
	return false
}

func expressionConsumesResult(expression string) bool {
	tree, err := parser.Parse(expression)
	if err != nil {
		return true // Unknown syntax must not arm a potentially consumed producer.
	}
	visitor := resultReferences{}
	ast.Walk(&tree.Node, &visitor)
	return visitor.consumed
}

type resultReferences struct{ consumed bool }

func (v *resultReferences) Visit(node *ast.Node) {
	member, ok := (*node).(*ast.MemberNode)
	if !ok || !resultProperty(member.Property, "result") {
		return
	}
	switch outputs := member.Node.(type) {
	case *ast.IdentifierNode:
		v.consumed = v.consumed || outputs.Value == "outputs"
	case *ast.MemberNode:
		v.consumed = v.consumed || resultProperty(outputs.Property, "outputs")
	}
}

func resultProperty(node ast.Node, name string) bool {
	property, ok := node.(*ast.StringNode)
	return ok && property.Value == name
}
