//go:build ignore

// Command guard_reachability proves both reachability checks from one loaded Go program.
// Spec: docs/plans/dependencies.json
package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"slices"
	"strings"

	"golang.org/x/tools/go/callgraph/rta"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

func main() {
	if len(os.Args) < 3 {
		os.Exit(1)
	}
	module := os.Args[1]
	rootNames, packageNames := strings.Fields(os.Args[2]), os.Args[3:]
	if !provenReachable(module, rootNames, packageNames) {
		os.Exit(1)
	}
}

func provenReachable(module string, rootNames, packageNames []string) bool {
	config := &packages.Config{
		Mode:  packages.LoadAllSyntax | packages.NeedModule,
		Tests: true,
		ParseFile: func(files *token.FileSet, name string, src []byte) (*ast.File, error) {
			// SSA and declaration matching get their bindings from go/types.
			return parser.ParseFile(files, name, src, parser.AllErrors|parser.ParseComments|parser.SkipObjectResolution)
		},
	}
	all, err := packages.Load(config, "./...")
	if err != nil || len(all) == 0 || packages.PrintErrors(all) != 0 {
		return false
	}
	roots := canonicalRoots(all, rootNames)
	if len(roots) == 0 || len(roots) != len(rootNames) || !packageClosure(roots, packageNames) {
		return false
	}
	program, initial := ssautil.AllPackages(all, ssa.InstantiateGenerics)
	program.Build()
	// The call graphs use SSA for dependencies and check declarations only in
	// the repository. Release the dependency syntax and type maps before RTA.
	packages.Visit(all, func(p *packages.Package) bool {
		if !inModule(p, module) {
			p.Syntax, p.TypesInfo = nil, nil
		}
		return true
	}, nil)
	var product []*ssa.Package
	for _, root := range roots {
		product = append(product, program.Package(root.Types))
	}
	return reachable(program, ssautil.MainPackages(initial), all, module) &&
		reachable(program, product, roots, module)
}

func canonicalRoots(all []*packages.Package, names []string) []*packages.Package {
	var roots []*packages.Package
	for _, p := range all {
		if p.ID == p.PkgPath && slices.Contains(names, p.PkgPath) {
			roots = append(roots, p)
		}
	}
	return roots
}

func packageClosure(roots []*packages.Package, packageNames []string) bool {
	seen := map[string]bool{}
	packages.Visit(roots, nil, func(p *packages.Package) { seen[p.PkgPath] = true })
	for _, name := range packageNames {
		if !seen[name] {
			return false
		}
	}
	return true
}

func reachable(program *ssa.Program, mains []*ssa.Package, scope []*packages.Package, module string) bool {
	if len(mains) == 0 {
		return false
	}
	var roots []*ssa.Function
	for _, main := range mains {
		if main == nil || main.Func("main") == nil || main.Func("init") == nil {
			return false
		}
		roots = append(roots, main.Func("init"), main.Func("main"))
	}
	positions := map[token.Position]bool{}
	for fn := range rta.Analyze(roots, false).Reachable {
		if fn.Pos().IsValid() || fn.Name() == "init" {
			positions[program.Fset.Position(fn.Pos())] = true
		}
	}
	proven := true
	packages.Visit(scope, func(p *packages.Package) bool {
		if proven && inModule(p, module) {
			proven = declarationsReached(program, p, positions)
		}
		return proven
	}, nil)
	return proven
}

func inModule(p *packages.Package, module string) bool {
	return p.PkgPath == module || strings.HasPrefix(p.PkgPath, module+"/")
}

func declarationsReached(program *ssa.Program, p *packages.Package, positions map[token.Position]bool) bool {
	for _, file := range p.Syntax {
		generated := ast.IsGenerated(file)
		for _, node := range file.Decls {
			decl, ok := node.(*ast.FuncDecl)
			if !ok {
				continue
			}
			fn, ok := p.TypesInfo.Defs[decl.Name].(*types.Func)
			if !ok {
				return false
			}
			ssaFunc := program.FuncValue(fn)
			if ssaFunc == nil {
				return false
			}
			position := program.Fset.Position(ssaFunc.Pos())
			// The diagnostic analyzer checks generated status by the filename after //line adjustment.
			if generated && position.Filename == p.Fset.File(file.Pos()).Name() {
				continue
			}
			if !positions[position] && !markerMethod(fn, decl) {
				return false
			}
		}
	}
	return true
}

func markerMethod(fn *types.Func, decl *ast.FuncDecl) bool {
	signature := fn.Signature()
	if signature.Recv() == nil || fn.Exported() || signature.Params() != nil ||
		signature.Results() != nil || decl.Body == nil || len(decl.Body.List) != 0 {
		return false
	}
	scope := fn.Pkg().Scope()
	for _, name := range scope.Names() {
		if t, ok := scope.Lookup(name).(*types.TypeName); ok {
			if iface, ok := t.Type().Underlying().(*types.Interface); ok && types.Implements(signature.Recv().Type(), iface) {
				return true
			}
		}
	}
	return false
}
