package argoworkflow

import (
	"encoding/json"
	"reflect"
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
		walkStrings(b, func(_, value string) string {
			consumed = consumed || holdValueConsumesResult(false, value)
			return value
		})
		if consumed || holdResultValue(reflect.ValueOf(v), false) {
			return true
		}
	}
	return false
}

// Keep schema fields distinct from user map keys, including metadata and items.
func holdResultValue(value reflect.Value, expression bool) bool {
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		return !value.IsNil() && holdResultValue(value.Elem(), expression)
	case reflect.Struct:
		return holdResultStruct(value)
	case reflect.Slice, reflect.Array:
		for i := range value.Len() {
			if holdResultValue(value.Index(i), false) {
				return true
			}
		}
	case reflect.Map:
		for _, key := range value.MapKeys() {
			if holdResultValue(value.MapIndex(key), false) {
				return true
			}
		}
	case reflect.String:
		return expression && holdValueConsumesResult(true, value.String())
	}
	return false
}

func holdResultStruct(value reflect.Value) bool {
	for i := range value.NumField() {
		field := value.Type().Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if !field.IsExported() || name == "-" {
			continue
		}
		if holdResultValue(value.Field(i), name == "expression" || name == "fromExpression") {
			return true
		}
	}
	return false
}

func holdValueConsumesResult(rawExpression bool, value string) bool {
	if value == "" {
		return false
	}
	if rawExpression {
		return expressionConsumesResult(value)
	}
	for _, tag := range holdTemplateTag.FindAllString(value, -1) {
		text := strings.TrimSpace(tag[2 : len(tag)-2])
		if expression, ok := strings.CutPrefix(text, "="); ok {
			if expressionConsumesResult(expression) {
				return true
			}
		} else if text == "outputs.result" || strings.HasSuffix(text, ".outputs.result") {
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
