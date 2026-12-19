package gitcache

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

// A forge command whose output overflowed its bound and then failed is still a
// forge failure: a credential URL in the forge's answer reaches no log line or
// answer, and the bound's own refusal stays.
func TestForgeOverflowFailureLogsOnlyItsClass(t *testing.T) {
	for _, owned := range []bool{false, true} {
		var logs []string
		c := &Cache{config: Config{Log: func(reason, detail string) { logs = append(logs, reason+": "+detail) }}}
		remote := &Remote{repository: "origin/team/widget"}
		if owned {
			owner := gitport.PromotionFailure{Repository: remote.repository, Source: strings.Repeat("a", 40), Stage: "publication read-back"}
			owner.Report = func(err *gitport.UnavailableError) { logs = append(logs, owner.Diagnostic(err).Error()) }
			remote.promotionFailure = &owner
		}
		output := &limitedWriter{writer: io.Discard, left: 1}
		if _, err := output.Write([]byte("more than the bound")); err == nil {
			t.Fatal("output bound did not refuse")
		}
		detail := &nativeDetail{}
		_, _ = detail.Write([]byte("fatal: unable to access 'https://fixture-user:credential-SENTINEL@forge.example/team/widget.git/': The requested URL returned error: 403"))
		err := c.commandFailure(command{remote: remote, args: []string{"ls-remote", "argument-SENTINEL"}, output: output}, detail, errors.New("exit status 128"))
		var outage *gitport.UnavailableError
		var limit *LimitError
		if !errors.As(err, &outage) || outage.Op != "forge" || !errors.As(err, &limit) {
			t.Fatalf("overflowed forge failure lost its class or its bound: %v", err)
		}
		if len(logs) != 1 || !strings.Contains(logs[0], "access refused") {
			t.Fatalf("forge failure was not logged once as its class: %q", logs)
		}
		for _, line := range append(logs, err.Error(), fmt.Sprint(err), publicerr.Classify(err).Error()) {
			if strings.Contains(line, "SENTINEL") {
				t.Fatalf("forge text reached a log line or answer: %q", line)
			}
		}
	}
}

// A local command whose output overflowed keeps its local text for the
// operator, as every local Git failure does (TestEveryURLArgumentIsAForgeCommand).
func TestLocalOverflowFailureKeepsItsBoundAndText(t *testing.T) {
	var logs []string
	c := &Cache{config: Config{Log: func(_, detail string) { logs = append(logs, detail) }}}
	output := &limitedWriter{writer: io.Discard, left: 1}
	_, _ = output.Write([]byte("more than the bound"))
	detail := &nativeDetail{}
	_, _ = detail.Write([]byte("fatal: local store detail"))
	err := c.commandFailure(command{args: []string{"ls-tree"}, output: output}, detail, errors.New("exit status 128"))
	var outage *gitport.UnavailableError
	var limit *LimitError
	if !errors.As(err, &outage) || outage.Op != "git" || !errors.As(err, &limit) || !strings.Contains(err.Error(), "local store detail") || len(logs) != 0 {
		t.Fatalf("local overflow changed: %v, logs %q", err, logs)
	}
}

// Local Git text stays in the operator's log (receive, ownership, reconcile,
// publication facts) because it can never hold a remote URL: the cache hands
// Git a remote URL only in a command that carries its Remote, so the forge's
// answer to it is classified (commandFailure), and a URL with a password never
// becomes a Remote (TestValidatedGitInputsContract, testInvalidUpstreamURLs).
func TestEveryURLArgumentIsAForgeCommand(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	set := token.NewFileSet()
	argumentLists := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		argumentLists += checkURLCommands(t, set, file)
	}
	if argumentLists < 6 {
		t.Fatalf("found %d remote URL argument lists; the guard no longer sees the forge commands", argumentLists)
	}
}

// checkURLCommands reports every command literal without a Remote in a
// function that puts a remote URL into an argument list, and counts the lists.
func checkURLCommands(t *testing.T, set *token.FileSet, file *ast.File) int {
	t.Helper()
	count := 0
	for _, decl := range file.Decls {
		function, ok := decl.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		urls := urlArgumentLists(function.Body)
		count += urls
		if urls == 0 {
			continue
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if literal, ok := node.(*ast.CompositeLit); ok && isCommandLiteral(literal) && !hasKey(literal, "remote") {
				t.Errorf("%s: a Git command next to a remote URL argument carries no Remote", set.Position(literal.Pos()))
			}
			return true
		})
	}
	return count
}

func urlArgumentLists(body *ast.BlockStmt) int {
	count := 0
	ast.Inspect(body, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if array, ok := literal.Type.(*ast.ArrayType); ok && fmt.Sprint(array.Elt) == "string" {
			for _, element := range literal.Elts {
				if selector, ok := element.(*ast.SelectorExpr); ok && selector.Sel.Name == "URL" {
					count++
				}
			}
		}
		return true
	})
	return count
}

func isCommandLiteral(literal *ast.CompositeLit) bool {
	name, ok := literal.Type.(*ast.Ident)
	return ok && name.Name == "command"
}

func hasKey(literal *ast.CompositeLit, key string) bool {
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if name, ok := pair.Key.(*ast.Ident); ok && name.Name == key {
				return true
			}
		}
	}
	return false
}

// The look gate is a local wait: one that ends is the caller's own context
// error, never a forge outage that would say forge work may still run.
func TestLookGateWaitIsALocalWait(t *testing.T) {
	c := &Cache{config: Config{Root: t.TempDir()}, gates: &repositoryGates{repos: make(map[string]chan struct{})}}
	p := filepath.Join(c.config.Root, "store")
	c.repositoryGate(p + "/look") <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := c.lookDue(ctx, p)
	var outage *gitport.UnavailableError
	if !errors.Is(err, context.Canceled) || errors.As(err, &outage) {
		t.Fatalf("look gate wait was not a local wait: %v", err)
	}
}
