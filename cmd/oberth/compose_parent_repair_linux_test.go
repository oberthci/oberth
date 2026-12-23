package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestComposedLocalCheckParentRepairPlacement(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	for _, kind := range []string{"steps", "dag", "defaults", "future", "leaf", "invalid leaf"} {
		t.Run(kind, func(t *testing.T) { checkLocalRepairPlacement(t, f, kind) })
	}
}

func checkLocalRepairPlacement(t *testing.T, f *composedFixture, kind string) {
	t.Helper()
	document, path := localRepairDocument(kind)
	f.git.Write(t, ".oberth/build.yaml", []byte(document))
	app, out, diagnostic := f.revokeApplication(t)
	app.directory = f.git.Work
	code := app.run(t.Context(), []string{"check", "main", "--repo", gittest.Repository, "--local", ".oberth/build.yaml"})
	if kind == "leaf" {
		if code != 0 {
			t.Fatal("valid leaf refused", diagnostic.String(), out.String())
		}
		return
	}
	reason := "repair annotation needs a container step"
	remedy := "Move oberth.ci/repair from this template to a container (leaf) step, or remove it."
	if kind == "future" {
		reason = "needs a newer server"
		remedy = "Use a server that supports the named Oberth feature, or remove it."
	} else if kind == "invalid leaf" {
		reason = "invalid repair declaration"
		remedy = "Set the template metadata annotation oberth.ci/repair to commit, or remove it."
	}
	output := strings.Join(strings.Fields(diagnostic.String()), " ")
	if code != 1 || !strings.Contains(output, path) || !strings.Contains(output, reason) || !strings.Contains(output, remedy) {
		t.Fatal("wrong check finding", kind, code, output, out.String())
	}
	if kind != "future" && strings.Contains(output, "needs a newer server") {
		t.Fatal("known repair annotation diagnosed as unknown", output)
	}
}

func localRepairDocument(kind string) (string, string) {
	document := composedWorkflow
	path := `spec.templates["build"].metadata.annotations["oberth.ci/repair"]`
	annotation := "    metadata:\n      annotations:\n        oberth.ci/repair: commit\n"
	switch kind {
	case "steps", "dag":
		path = `spec.templates["parent"].metadata.annotations["oberth.ci/repair"]`
		form := "    steps:\n    - - name: build\n        template: build\n"
		if kind == "dag" {
			form = "    dag:\n      tasks:\n      - name: build\n        template: build\n"
		}
		document = strings.Replace(document, "entrypoint: build", "entrypoint: parent", 1)
		document += "  - name: parent\n" + annotation + form
	case "defaults":
		path = `spec.templateDefaults.metadata.annotations["oberth.ci/repair"]`
		document = strings.Replace(document, "  templates:\n", "  templateDefaults:\n"+annotation+"  templates:\n", 1)
	default:
		if kind == "future" {
			annotation = strings.ReplaceAll(annotation, "repair", "future")
			path = strings.ReplaceAll(path, "repair", "future")
		} else if kind == "invalid leaf" {
			annotation = strings.ReplaceAll(annotation, "commit", "invalid")
		}
		document = strings.Replace(document, "  - name: build\n", "  - name: build\n"+annotation, 1)
	}
	if kind == "invalid leaf" {
		path = strings.ReplaceAll(path, `["oberth.ci/repair"]`, `[oberth.ci/repair]`)
	}
	return document, path
}
