package argojob

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// Collection test files: named for collection, or built on the collection fixture.
func collectionTestFile(name string, file *ast.File) bool {
	if strings.Contains(filepath.Base(name), "collection") {
		return true
	}
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok && (id.Name == "collectionFixture" || id.Name == "collectionNative") {
			found = true
		}
		return !found
	})
	return found
}

// fixedCollectionWindows lists each context window that a collection test
// file opens outside testwait.Collection.
func fixedCollectionWindows(fset *token.FileSet, name string, file *ast.File) []string {
	if !collectionTestFile(name, file) {
		return nil
	}
	var found []string
	for _, decl := range file.Decls {
		ast.Inspect(decl, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if ok && pkg.Name == "context" && (strings.HasPrefix(sel.Sel.Name, "WithTimeout") || strings.HasPrefix(sel.Sel.Name, "WithDeadline")) {
				found = append(found, fset.Position(call.Pos()).String()+": context."+sel.Sel.Name)
			}
			return true
		})
	}
	return found
}

func TestCollectionTestsUseTheTestDeadline(t *testing.T) {
	fixture := "package argojob_test\nfunc TestX(t *testing.T) {\n\tdb := collectionFixture(t)\n\tctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)\n}\n"
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "assist_fixture_test.go", fixture, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := fixedCollectionWindows(fset, "assist_fixture_test.go", parsed); len(got) != 1 {
		t.Fatal("the rule missed a fixed window in a collection test", got)
	}
	names, err := filepath.Glob("*_test.go")
	if err != nil || len(names) == 0 {
		t.Fatal("no test files", err)
	}
	// The command's collection tests drive the same paced executor.
	commands, err := filepath.Glob("../../cmd/oberth/*collection*_test.go")
	if err != nil || len(commands) == 0 {
		t.Fatal("no command collection test files", err)
	}
	names = append(names, commands...)
	for _, name := range names {
		parsed, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, window := range fixedCollectionWindows(fset, name, parsed) {
			t.Error(window, "is a fixed window over rate-limited collection reads; use testwait.Collection(t)")
		}
	}
}
