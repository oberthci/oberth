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

type reachabilityScope struct {
	roots    []*ssa.Function
	required map[token.Position]struct{}
}

type reachabilityProof struct {
	program        *ssa.Program
	tests, product reachabilityScope
}

func provenReachable(module string, rootNames, packageNames []string) bool {
	proof := loadReachability(module, rootNames, packageNames)
	if proof == nil {
		return false
	}
	proof.program.Build()
	compactReachabilityProgram(proof.program)
	return proof.tests.proven(proof.program.Fset) && proof.product.proven(proof.program.Fset)
}

func loadReachability(module string, rootNames, packageNames []string) *reachabilityProof {
	config := &packages.Config{
		Mode:  packages.LoadAllSyntax,
		Tests: true,
		ParseFile: func(files *token.FileSet, filename string, source []byte) (*ast.File, error) {
			return parser.ParseFile(files, filename, source, parser.AllErrors|parser.ParseComments|parser.SkipObjectResolution)
		},
	}
	all, err := packages.Load(config, "./...")
	if err != nil || len(all) == 0 || packages.PrintErrors(all) != 0 {
		return nil
	}
	roots := canonicalRoots(all, rootNames)
	if len(roots) == 0 || len(roots) != len(rootNames) || !packageClosure(roots, packageNames) {
		return nil
	}
	program, initial := ssautil.AllPackages(all, ssa.InstantiateGenerics)
	var product []*ssa.Package
	for _, root := range roots {
		product = append(product, program.Package(root.Types))
	}
	tests, ok := loadScope(program, ssautil.MainPackages(initial), all, module)
	if !ok {
		return nil
	}
	production, ok := loadScope(program, product, roots, module)
	if !ok {
		return nil
	}
	// SSA releases each package's syntax and type information as it builds.
	// Keep only the roots and declaration positions so the loader does not retain those allocations.
	return &reachabilityProof{program: program, tests: tests, product: production}
}

// The pinned RTA reads call sites, interface conversions and function-valued
// operands. Drop other instructions and their reverse use lists after SSA
// construction. Methods synthesized later by RTA still have their full bodies.
func compactReachabilityProgram(program *ssa.Program) {
	seen := make(map[*ssa.Function]bool)
	for _, pkg := range program.AllPackages() {
		for _, member := range pkg.Members {
			switch member := member.(type) {
			case *ssa.Function:
				compactFunction(member, seen)
			case *ssa.Type:
				if named, ok := member.Type().(*types.Named); ok {
					for method := range named.Methods() {
						compactFunction(program.FuncValue(method), seen)
					}
				}
			}
		}
	}
}

func compactFunction(fn *ssa.Function, seen map[*ssa.Function]bool) {
	if fn == nil || seen[fn] {
		return
	}
	seen[fn] = true
	// New instantiations can still need the syntax of generic declarations.
	if declaration, ok := fn.Syntax().(*ast.FuncDecl); ok && fn.TypeParams().Len() == 0 {
		declaration.Body = nil
	}
	for _, child := range fn.AnonFuncs {
		compactFunction(child, seen)
	}
	for _, param := range fn.Params {
		*param.Referrers() = nil
	}
	for _, free := range fn.FreeVars {
		*free.Referrers() = nil
	}
	if refs := fn.Referrers(); refs != nil {
		*refs = nil
	}
	var operands [32]*ssa.Value
	for _, block := range fn.Blocks {
		kept := block.Instrs[:0]
		for _, instruction := range block.Instrs {
			if value, ok := instruction.(ssa.Value); ok {
				if refs := value.Referrers(); refs != nil {
					*refs = nil
				}
			}
			_, call := instruction.(ssa.CallInstruction)
			_, conversion := instruction.(*ssa.MakeInterface)
			relevant := call || conversion
			for _, operand := range instruction.Operands(operands[:0]) {
				if target, ok := (*operand).(*ssa.Function); ok {
					compactFunction(target, seen)
					relevant = true
				}
			}
			if relevant {
				kept = append(kept, instruction)
			}
		}
		clear(block.Instrs[len(kept):])
		block.Instrs = kept
	}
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

func loadScope(program *ssa.Program, mains []*ssa.Package, scope []*packages.Package, module string) (reachabilityScope, bool) {
	proof := reachabilityScope{required: make(map[token.Position]struct{})}
	if len(mains) == 0 {
		return proof, false
	}
	for _, main := range mains {
		if main == nil || main.Func("main") == nil || main.Func("init") == nil {
			return proof, false
		}
		proof.roots = append(proof.roots, main.Func("init"), main.Func("main"))
	}
	valid := true
	packages.Visit(scope, func(p *packages.Package) bool {
		if valid && (p.PkgPath == module || strings.HasPrefix(p.PkgPath, module+"/")) {
			valid = collectDeclarations(program, p, proof.required)
		}
		return valid
	}, nil)
	return proof, valid
}

func (scope reachabilityScope) proven(files *token.FileSet) bool {
	for fn := range rta.Analyze(scope.roots, false).Reachable {
		if fn.Pos().IsValid() || fn.Name() == "init" {
			delete(scope.required, files.Position(fn.Pos()))
			if len(scope.required) == 0 {
				return true
			}
		}
	}
	return len(scope.required) == 0
}

func collectDeclarations(program *ssa.Program, p *packages.Package, required map[token.Position]struct{}) bool {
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
			if !markerMethod(fn, decl) {
				required[position] = struct{}{}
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
