package argojob

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// CollectionContext bounds a collection test by the test deadline, never by a
// fixed window: the real read limiter paces collection, so load stretches it.
// A window that reaches the deadline fails the test, so no test passes
// without the stop signal it waits for.
func CollectionContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	deadline, ok := t.Deadline()
	if !ok {
		t.Fatal("collection requires an outer test deadline")
	}
	// Reserve time for assertions and cleanup after the deadline.
	ctx, cancel := context.WithDeadline(t.Context(), deadline.Add(-5*time.Second))
	t.Cleanup(func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Error("collection window expired before its stop signal")
		}
	})
	return ctx, cancel
}

func TestCollectionContextExpiryFailsTheTest(t *testing.T) {
	if os.Getenv("OBERTH_COLLECTION_WINDOW_EXPIRES") == "1" {
		// The 5 s test deadline leaves no window: it has expired on creation.
		ctx, cancel := CollectionContext(t)
		defer cancel()
		<-ctx.Done()
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCollectionContextExpiryFailsTheTest$", "-test.count=1", "-test.timeout=5s")
	cmd.Env = append(os.Environ(), "OBERTH_COLLECTION_WINDOW_EXPIRES=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "collection window expired before its stop signal") {
		t.Fatal("an expired collection window passed", err, string(out))
	}
}

// Collection test files: named collection*, or built on the collection fixture.
func collectionTestFile(name string, file *ast.File) bool {
	if strings.HasPrefix(filepath.Base(name), "collection") {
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
// file opens outside CollectionContext.
func fixedCollectionWindows(fset *token.FileSet, name string, file *ast.File) []string {
	if !collectionTestFile(name, file) {
		return nil
	}
	var found []string
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "CollectionContext" {
			continue
		}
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
	for _, name := range names {
		parsed, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, window := range fixedCollectionWindows(fset, name, parsed) {
			t.Error(window, "is a fixed window over rate-limited collection reads; use CollectionContext(t)")
		}
	}
}
