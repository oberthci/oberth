package api_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestBInspectionSurfaceContract(t *testing.T) {
	f := setup(t, nil)
	registry, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	tools := listTools(t, registry, admin())
	for _, name := range []string{"run_continue", "run_hold_patch"} {
		if _, ok := apicontract.Required(name); ok {
			t.Fatal("removed tool remains", name)
		}
		for _, tool := range tools {
			if tool.Name == name {
				t.Fatal("removed tool advertised", name)
			}
		}
		if w := rpc(f, name, map[string]any{"id": "12345678"}); !strings.Contains(w.Body.String(), "error") && !strings.Contains(w.Body.String(), "isError") {
			t.Fatal("removed tool remains callable", name)
		}
	}
	for _, tool := range tools {
		if tool.Name != "run_hold_exec" {
			continue
		}
		for _, word := range []string{"Git commit and update-ref commands are refused before dispatch.", "Commit outside the hold.", "Git reads: status, diff, log, show, reflog HEAD, remote show, tag -l, `git branch --list`.", "step identity/mounts", "may change files and downstream outputs", "read secrets", "An assisted run is never promotion evidence.", "even on failure", "argument count and SHA-256", "never arguments", "one exec at a time", "patch reads refuse during exec", "resume stops it", "Git rollback also stops processes started by that exec and returns a refusal"} {
			if !strings.Contains(tool.Description, word) {
				t.Fatal("inspection warning missing", word)
			}
		}
	}
}
