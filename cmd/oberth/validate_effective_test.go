package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

const optionalWorkflow = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: demo
  templateDefaults:
    container:
      image: example.test/app:1
      env: [{name: STEP, value: inherited}]
  templates:
    - name: demo
      container:
        command: [echo]
    - name: custom
      container:
        image: example.test/app:2
        command: [echo]
`

func TestValidateEffectiveIsOfflineAndExplicit(t *testing.T) {
	app, out, diag := fixture(t, fake.Bindings())
	app.directory = t.TempDir()
	if err := os.WriteFile(filepath.Join(app.directory, "demo.yaml"), []byte(optionalWorkflow), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--json"}, {"--effective", "--json"}, {"--effective"}} {
		out.Reset()
		if code := app.run(t.Context(), append([]string{"validate", "demo.yaml"}, args...)); code != 0 {
			t.Fatal(code, diag.String(), out.String())
		}
		if args[len(args)-1] == "--json" {
			checkEffectiveJSON(t, out.Bytes(), len(args) == 2)
		} else if !strings.Contains(out.String(), "example.test/app:1") || !strings.Contains(out.String(), "custom") {
			t.Fatal("effective templates missing", out.String())
		}
	}
}

func checkEffectiveJSON(t *testing.T, data []byte, enabled bool) {
	t.Helper()
	var result struct {
		Effective []struct {
			Name      string
			Container struct {
				Image string
				Env   []struct{ Value string }
			}
		}
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	got := result.Effective
	if !enabled {
		if got != nil {
			t.Fatal("effective output must be opt-in")
		}
		return
	}
	if len(got) != 2 || got[0].Name != "demo" || got[0].Container.Image != "example.test/app:1" || got[1].Container.Image != "example.test/app:2" || len(got[1].Container.Env) != 1 || got[1].Container.Env[0].Value != "inherited" {
		t.Fatal("merge or overrides lost", got)
	}
}

func TestCheckLocalSelectsOnlyOptionalFiles(t *testing.T) {
	for _, path := range []string{".oberth/demo.yaml", ".oberth/build.yaml", ".oberth/release.yaml"} {
		t.Run(path, func(t *testing.T) { checkLocalSelection(t, path) })
	}
}

func checkLocalSelection(t *testing.T, path string) {
	t.Helper()
	b := fake.Bindings()
	live := &fake.Handler[apicontract.RunCheckArgs, apicontract.RunCheckResult]{Value: apicontract.RunCheckResult{OK: true}}
	b.RunCheck.Handler = live
	app, out, diagnostic := fixture(t, b)
	app.directory = t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "oberth.repository", "source/team/widget"}, {"config", "oberth.uplinkProfile", "joined"}} {
		if _, err := runGit(t.Context(), app.directory, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(app.directory, ".oberth"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app.directory, path), []byte(optionalWorkflow), 0600); err != nil {
		t.Fatal(err)
	}
	if code := app.run(t.Context(), []string{"check", "--local", path, "--json"}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	requests, _, calls := live.Observed()
	if calls != 1 || len(requests[0].Files) != 1 || requests[0].Files[0].Path != path {
		t.Fatal("wrong overlay", requests)
	}
	want := ""
	if path == ".oberth/demo.yaml" {
		want = path
	}
	if requests[0].File != want {
		t.Fatalf("file=%q, want %q", requests[0].File, want)
	}
}
