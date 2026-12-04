package argoworkflow

import (
	"regexp"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

var holdDependsOperand = regexp.MustCompile(`[a-zA-Z0-9][a-zA-Z0-9-]*(\.[a-zA-Z]+)?`)

func holdDependsTasks(task *wf.DAGTask, named map[string]*call) ([]string, bool) {
	dependencies, ok := holdSuccessDependencies(task)
	if !ok {
		return nil, false
	}
	for _, name := range dependencies {
		c := named[name]
		if c == nil || c.target == nil || name == task.Name || holdMayStillRun(c.target.template) {
			return nil, false
		}
	}
	return dependencies, true
}

func holdSuccessDependencies(task *wf.DAGTask) ([]string, bool) {
	if task == nil || task.Depends != "" && len(task.Dependencies) > 0 {
		return nil, false
	}
	dependencies := append([]string{}, task.Dependencies...)
	expression := holdDependsOperand.ReplaceAllStringFunc(task.Depends, func(operand string) string {
		parts := strings.Split(operand, ".")
		if len(parts) == 2 && parts[1] != "Succeeded" {
			dependencies = append(dependencies, "")
		}
		dependencies = append(dependencies, parts[0])
		return "true"
	})
	for _, name := range dependencies {
		if name == "" {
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
	// Completion alone is insufficient: native retry/resume can replay a
	// failed ancestor on the kept claim after a secret writer has run. Only
	// positive success conjunctions prove ordering. Bare names (including
	// dependencies) also accept Skipped, which wrote nothing, and Daemoned;
	// holdDependsTasks excludes templates that can still be running.
	return dependencies, visitor.valid
}

type holdDependsGrammar struct{ valid bool }

func (v *holdDependsGrammar) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.BoolNode:
	case *ast.BinaryNode:
		v.valid = v.valid && n.Operator == "&&"
	default:
		v.valid = false
	}
}
