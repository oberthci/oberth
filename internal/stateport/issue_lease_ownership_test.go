package stateport

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

func TestIssueLeaseRunProjectionHasOneOwner(t *testing.T) {
	for _, name := range []string{"../store/issue_lease.go", "fake/issue_lease.go"} {
		tree, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			if v, ok := n.(*ast.BasicLit); ok && v.Kind == token.STRING {
				s, e := strconv.Unquote(v.Value)
				if e != nil {
					t.Fatal(e)
				}
				if s == "waiting for a lock" {
					t.Error(name, "duplicates the shared run projection policy")
				}
			}
			return true
		})
	}
}
