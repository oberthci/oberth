package main

import (
	"strings"
	"testing"
)

func TestExplicitTestGrantIsTheOnlyExceptionToADenyRule(t *testing.T) {
	p := fixture(t)
	p.Rules = []rule{{ID: 2, From: []string{"@C2"}, To: []string{"@C1"}, Effect: "deny"}}
	body := "package b\nimport alias \"example.invalid/unit/component/a\"\nvar _=alias.Value\n"
	require(t, scan(t, p, map[string]string{"component/b/a_test.go": body}), "DEP02")
	p.TestAllow["component/b"] = []string{"component/a"}
	clean(t, scan(t, p, map[string]string{"component/b/a_test.go": body}))
	require(t, scan(t, p, map[string]string{"component/b/prod.go": body}), "DEP02")
}

func TestExecutableWritesRequireSharedHelper(t *testing.T) {
	for _, tc := range []struct {
		name, file, call string
		deny             bool
	}{
		{"write script", "component/a/a_test.go", `os.WriteFile("script", nil, 0700)`, true},
		{"open script", "component/a/a_test.go", `os.OpenFile("script", os.O_WRONLY, 0o755)`, true},
		{"execute only", "component/a/a_test.go", `os.WriteFile("script", nil, 0111)`, true},
		{"decimal mode", "component/a/a_test.go", `os.WriteFile("script", nil, 493)`, true},
		{"support", "component/a/contracttest/a.go", `os.WriteFile("script", nil, 0555)`, true},
		{"declared support", "shared/a.go", `os.WriteFile("script", nil, 0700)`, true},
		{"variable write mode", "component/a/a_test.go", `mode := os.FileMode(0700); os.WriteFile("script", nil, mode)`, true},
		{"variable open mode", "component/a/a_test.go", `mode := os.FileMode(0755); os.OpenFile("script", os.O_WRONLY, mode)`, true},
		{"expression mode", "component/a/a_test.go", `os.WriteFile("script", nil, 0600 | 0100)`, true},
		{"data", "component/a/a_test.go", `os.WriteFile("data", nil, 0600)`, false},
		{"production", "component/a/a.go", `os.WriteFile("script", nil, 0700)`, false},
		{"shared writer", "internal/testwait/a.go", `os.WriteFile("script", nil, 0700)`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture(t)
			p.Packages["shared"] = struct {
				Owner, Kind string
				Consumers   []string
			}{"C1", "test_only", nil}
			p.Components["C1"] = append(p.Components["C1"], "internal/testwait")
			body := "// Package fixture follows its contract.\n// Spec: docs/plans/contract.md#behavior\npackage fixture\nimport os \"os\"\nfunc write(){ " + tc.call + " }\n"
			hits := scan(t, p, map[string]string{tc.file: body})
			if tc.deny {
				require(t, hits, "TEST-EXEC")
				if !strings.Contains(strings.Join(hits, "\n"), "write programs with testwait.WriteExecutable") {
					t.Fatal(hits)
				}
			} else {
				clean(t, hits)
			}
		})
	}
}

func TestExecutableWritesResolveImports(t *testing.T) {
	for _, tc := range []struct {
		name, imports, body string
		deny                bool
	}{
		{"alias", `files "os"`, `func write(){ files.WriteFile("script", nil, 0700) }`, true},
		{"raw import", "`os`", `func write(){ os.WriteFile("script", nil, 0700) }`, true},
		{"dot import", `. "os"`, `func write(){ OpenFile("script", O_WRONLY, 0700) }`, true},
		{"parentheses", `"os"`, `func write(){ (os.WriteFile)("script", nil, (0700)) }`, true},
		{"shadow", `"os"`, `var _ = os.ErrNotExist
func write(os interface { WriteFile(string, []byte, int) error }) { os.WriteFile("memory", nil, 0700) }`, false},
		{"shadow alias", `files "os"`, `var _ = files.ErrNotExist
func write(files interface { OpenFile(string, int, int) error }) { files.OpenFile("memory", 0, 0700) }`, false},
		{"shadow dot", `. "os"`, `var _ = ErrNotExist
func write(){ WriteFile := func(string, []byte, int) error { return nil }; WriteFile("memory", nil, 0700) }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture(t)
			body := "package fixture\nimport " + tc.imports + "\n" + tc.body
			hits := scan(t, p, map[string]string{"component/a/a_test.go": body})
			if tc.deny {
				require(t, hits, "TEST-EXEC")
			} else {
				clean(t, hits)
			}
		})
	}
}
