package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

func TestIssueLeaseLookupAvoidsHistoricalCorrelation(t *testing.T) {
	tree, err := parser.ParseFile(token.NewFileSet(), "issue_lease.go", nil, 0)
	requireOK(t, err)
	ast.Inspect(tree, func(n ast.Node) bool {
		if v, ok := n.(*ast.BasicLit); ok && v.Kind == token.STRING {
			s, e := strconv.Unquote(v.Value)
			requireOK(t, e)
			s = strings.ToLower(strings.Join(strings.Fields(s), ""))
			if strings.Contains(s, "exists(select1fromjson_each") {
				t.Error("live lease membership correlates every history row with session JSON")
			}
		}
		return true
	})
}
