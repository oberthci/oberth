package main

import (
	"go/ast"
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"time"
)

func shortClockLines(f source) []int {
	var lines []int
	imports := map[string]string{}
	for _, spec := range f.node.Imports {
		pkg, _ := strconv.Unquote(spec.Path.Value)
		alias := pkg[strings.LastIndex(pkg, "/")+1:]
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		imports[alias] = pkg
	}
	ast.Inspect(f.node, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && clockSelector(call.Fun, imports) == "testing/synctest.Test" {
			return false
		}
		if block, ok := n.(*ast.BlockStmt); ok {
			for _, pos := range clocksBeforeStartup(block, imports) {
				lines = append(lines, f.positions.Position(pos).Line)
			}
		}
		return true
	})
	return lines
}

func clocksBeforeStartup(block *ast.BlockStmt, imports map[string]string) []token.Pos {
	var pending, findings []token.Pos
	for _, statement := range block.List {
		ast.Inspect(statement, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BlockStmt, *ast.FuncLit:
				return false
			case *ast.UnaryExpr:
				return n.Op != token.ARROW
			case *ast.CallExpr:
				if shortTestClock(n, imports) {
					pending = append(pending, n.Pos())
				} else if len(pending) > 0 && testStartup(n, imports) {
					findings = append(findings, pending...)
					pending = nil
				}
			}
			return true
		})
	}
	return findings
}

func clockSelector(expr ast.Expr, imports map[string]string) string {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	base, ok := selector.X.(*ast.Ident)
	if !ok || base.Obj != nil || imports[base.Name] == "" {
		return ""
	}
	return imports[base.Name] + "." + selector.Sel.Name
}

func shortTestClock(call *ast.CallExpr, imports map[string]string) bool {
	arg := 0
	name := clockSelector(call.Fun, imports)
	switch name {
	case "time.After", "time.NewTimer", "time.AfterFunc":
	case "context.WithTimeout", "context.WithTimeoutCause", "context.WithDeadline", "context.WithDeadlineCause":
		arg = 1
	default:
		return false
	}
	if len(call.Args) <= arg {
		return false
	}
	value := call.Args[arg]
	if strings.HasPrefix(name, "context.WithDeadline") {
		add, ok := value.(*ast.CallExpr)
		if !ok || !testDeadlineAdd(add, imports) {
			return false
		}
		value = add.Args[0]
	}
	duration := testDuration(value, imports)
	if duration.Kind() != constant.Int {
		return false
	}
	nanos, ok := constant.Int64Val(duration)
	return ok && nanos > 0 && nanos < int64(5*time.Second)
}

func testDeadlineAdd(add *ast.CallExpr, imports map[string]string) bool {
	method, ok := add.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Add" || len(add.Args) != 1 {
		return false
	}
	now, ok := method.X.(*ast.CallExpr)
	return ok && clockSelector(now.Fun, imports) == "time.Now"
}

func testDuration(value ast.Expr, imports map[string]string) constant.Value {
	switch value := value.(type) {
	case *ast.ParenExpr:
		return testDuration(value.X, imports)
	case *ast.BasicLit:
		return constant.MakeFromLiteral(value.Value, value.Kind, 0)
	case *ast.BinaryExpr:
		if value.Op == token.MUL || value.Op == token.ADD || value.Op == token.SUB {
			left, right := testDuration(value.X, imports), testDuration(value.Y, imports)
			if left.Kind() == constant.Int && right.Kind() == constant.Int {
				return constant.BinaryOp(left, value.Op, right)
			}
		}
	case *ast.SelectorExpr:
		units := map[string]time.Duration{
			"time.Second": time.Second, "time.Millisecond": time.Millisecond,
			"time.Microsecond": time.Microsecond, "time.Nanosecond": time.Nanosecond,
			"time.Minute": time.Minute, "time.Hour": time.Hour,
		}
		if duration := units[clockSelector(value, imports)]; duration != 0 {
			return constant.MakeInt64(int64(duration))
		}
	}
	return constant.MakeUnknown()
}

func testStartup(call *ast.CallExpr, imports map[string]string) bool {
	switch clockSelector(call.Fun, imports) {
	case "os.StartProcess", "net.Listen", "net.ListenPacket", "net/http.ListenAndServe", "net/http/httptest.NewServer", "net/http/httptest.NewTLSServer":
		return true
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch clockSelector(testStartupFunction(method.X), imports) {
	case "os/exec.Command", "os/exec.CommandContext":
		return slices.Contains([]string{"Start", "Run", "Output", "CombinedOutput"}, method.Sel.Name)
	case "net/http/httptest.NewUnstartedServer":
		return method.Sel.Name == "Start" || method.Sel.Name == "StartTLS"
	}
	return false
}

func testStartupFunction(receiver ast.Expr) ast.Expr {
	if name, ok := receiver.(*ast.Ident); ok && name.Obj != nil {
		if assign, ok := name.Obj.Decl.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 {
			receiver = assign.Rhs[0]
		}
	}
	if call, ok := receiver.(*ast.CallExpr); ok {
		return call.Fun
	}
	return nil
}
