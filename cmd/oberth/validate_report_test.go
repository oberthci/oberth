package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestValidateWarnsAboutUnstoredArtifact(t *testing.T) {
	app, out, diag := fixture(t, fake.Bindings())
	app.directory = t.TempDir()
	body := `apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: main
  templates:
  - name: main
    container: {image: example.test/check:1, command: [sh, -c], args: ['echo ok > /tmp/summary']}
    outputs:
      artifacts:
      - {name: summary, path: /tmp/summary}
`
	if err := os.WriteFile(filepath.Join(app.directory, "workflow.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if code := app.run(t.Context(), []string{"validate", "workflow.yaml"}); code != 0 || strings.Count(strings.Join(strings.Fields(out.String()), " "), "output artifact has no location") != 1 {
		t.Fatal(code, out.String(), diag.String())
	}
}
