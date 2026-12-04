package argoworkflow

import (
	"regexp"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

var holdDependsOperand = regexp.MustCompile(`[a-zA-Z0-9][a-zA-Z0-9-]*(\.[a-zA-Z]+)?`)

func holdTaskResult(result string) bool {
	return slices.Contains(strings.Fields("Succeeded Failed Errored Skipped Omitted Daemoned AnySucceeded AllFailed"), result)
}

func holdDependsTasks(task *wf.DAGTask, named map[string]*call) ([]string, bool) {
	if task == nil || task.Depends != "" && len(task.Dependencies) > 0 {
		return nil, false
	}
	dependencies := append([]string{}, task.Dependencies...)
	expression := holdDependsOperand.ReplaceAllStringFunc(task.Depends, func(operand string) string {
		parts := strings.Split(operand, ".")
		if len(parts) == 2 && !holdTaskResult(parts[1]) {
			dependencies = append(dependencies, "")
		}
		dependencies = append(dependencies, parts[0])
		return "true"
	})
	for _, name := range dependencies {
		if named[name] == nil || name == task.Name {
			return nil, false
		}
	}
	if expression == "" {
		return dependencies, true
	}
	tree, err := parser.Parse(expression)
	if err != nil {
		return nil, false
	}
	visitor := holdDependsGrammar{valid: true}
	ast.Walk(&tree.Node, &visitor)
	// Argo's evaluateDependsLogic waits for EVERY referenced task to be
	// fulfilled before evaluating either && or ||. Daemon tasks are excluded
	// by the invocation ordering proof because fulfilled need not mean exited.
	return dependencies, visitor.valid
}

type holdDependsGrammar struct{ valid bool }

func (v *holdDependsGrammar) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.BoolNode:
	case *ast.UnaryNode:
		v.valid = v.valid && n.Operator == "!"
	case *ast.BinaryNode:
		v.valid = v.valid && (n.Operator == "&&" || n.Operator == "||")
	default:
		v.valid = false
	}
}
