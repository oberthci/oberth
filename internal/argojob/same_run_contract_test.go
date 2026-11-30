package argojob

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistNoLegacyResumeSymbols(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, folder := range []string{"internal/logcontract", "internal/runlog", "internal/argojob", "internal/app", "internal/service", "internal/store", "internal/nativebinding", "internal/stateport", "cmd/oberth"} {
		err := filepath.WalkDir(filepath.Join(root, folder), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			return checkLegacySource(t, path)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
func checkLegacySource(t *testing.T, path string) error {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, old := range []string{"BeforeMarker", "AfterMarker", "beforeMarker", "afterMarker", "markerOffset", "snapshotBound", "boundSnapshot", "PlanInPod", ".InPod", "ResumeHold", "ResumeExport", "RerunMarker", "stageRerun", "applyRerunSnapshot", "verifyRerunSnapshot", "keptUntracked", "dispatchInPod", "relabelInPod"} {
		if strings.Contains(string(body), old) {
			t.Errorf("removed live-hold symbol remains: %s in %s", old, path)
		}
	}
	tree, err := parser.ParseFile(token.NewFileSet(), path, body, 0)
	if err != nil {
		return err
	}
	ast.Inspect(tree, func(node ast.Node) bool {
		if bareExecComparison(node) {
			t.Errorf("bare exec branch remains in %s", path)
		}
		return true
	})
	return nil
}
func bareExecComparison(node ast.Node) bool {
	expression, ok := node.(*ast.BinaryExpr)
	if !ok {
		return false
	}
	member, ok := expression.X.(*ast.SelectorExpr)
	if !ok || member.Sel.Name != "Kind" {
		return false
	}
	value, ok := expression.Y.(*ast.BasicLit)
	if !ok {
		return false
	}
	text, _ := strconv.Unquote(value.Value)
	return text == "exec"
}
func TestAssistOnlyCycleTaints(t *testing.T) {
	q := stateport.HoldAction{RunID: "run", NodeID: "node", PodUID: "pod", Step: "build", Kind: "exec", Argv: []string{"true"}, TimeoutS: 60}
	if q.Valid() {
		t.Fatal("bare exec still admits an uncounted taint")
	}
	q.Kind = "cycle"
	q.Cycle = &stateport.AssistCycleChange{Operation: "exec", Generation: 1, NativeUID: "native"}
	if !q.Valid() {
		t.Fatal("generation-bound exec is unavailable")
	}
}
