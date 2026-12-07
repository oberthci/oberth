package argojob

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// The runtime predicates agreed before this fix; enforce reuse at the source boundary.
func TestAssignedEvictionScopeShared(t *testing.T) {
	for _, caller := range []struct{ file, name string }{{"pressure.go", "pressureDiagnosis"}, {"failure_evidence.go", "pod"}, {"failure_events.go", "node"}} {
		file, err := parser.ParseFile(token.NewFileSet(), caller.file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		shared := false
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != caller.name {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if ok && id.Name == "assignedEvictedPod" {
					shared = true
				}
				return true
			})
		}
		if !shared {
			t.Errorf("%s:%s must reuse assignedEvictedPod", caller.file, caller.name)
		}
	}
}
