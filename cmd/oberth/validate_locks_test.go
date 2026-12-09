package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestValidateLocksAdmitMutexesAndRefuseSemaphores(t *testing.T) {
	t.Parallel()
	for _, lock := range []string{"mutexes: [{name: forge/org/repo/build}]", "semaphores: [{configMapKeyRef: {name: oberth-sync-limits, key: build}}]"} {
		for _, carrier := range []string{"workflow", "steps"} {
			for _, format := range []string{"text", "json"} {
				t.Run(lock+"/"+carrier+"/"+format, func(t *testing.T) {
					validateLockCase(t, lock, carrier, format)
				})
			}
		}
	}
}

func validateLockCase(t *testing.T, lock, carrier, format string) {
	t.Helper()
	app, out, diagnostic := fixture(t, fake.Bindings())
	app.directory = t.TempDir()
	body := "apiVersion: argoproj.io/v1alpha1\nkind: Workflow\nspec:\n  entrypoint: parent\n  templates:\n  - name: parent\n    steps: [[{name: child, template: leaf}]]\n  - name: leaf\n    container: {image: example.test/image:1, command: ['true']}\n"
	where, replacement := "spec:\n", "spec:\n  synchronization: {"+lock+"}\n"
	path := "spec.synchronization"
	if carrier == "steps" {
		where, replacement = "  - name: parent\n", "  - name: parent\n    synchronization: {"+lock+"}\n"
		path = `spec.templates["parent"].synchronization`
	}
	body = strings.Replace(body, where, replacement, 1)
	if err := os.WriteFile(filepath.Join(app.directory, "workflow.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"validate", "workflow.yaml"}
	if format == "json" {
		args = append(args, "--json")
	}
	code := app.run(t.Context(), args)
	if strings.HasPrefix(lock, "semaphores:") {
		if code != 1 {
			t.Fatal("semaphore did not refuse", carrier, code, out.String(), diagnostic.String())
		}
		if format == "text" {
			out = diagnostic
		}
		assertSemaphoreValidation(t, out, path+".semaphores[0]", format)
		return
	}
	if code != 0 {
		t.Fatal("lock placement refused", carrier, code, diagnostic.String())
	}
	assertLockOutput(t, out, path, format)
}

func assertLockOutput(t *testing.T, out *bytes.Buffer, path, format string) {
	t.Helper()
	if format == "json" {
		var result validationResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || !result.OK || len(result.Findings) != 1 || !result.Findings[0].Advisory || result.Findings[0].Path != path {
			t.Fatal("advisory absent from JSON", out.String(), err)
		}
	} else if !strings.Contains(out.String(), path) || !strings.Contains(out.String(), "leaf templates") {
		t.Fatal("advisory absent from text", out.String())
	}
}

func assertSemaphoreValidation(t *testing.T, out *bytes.Buffer, path, format string) {
	t.Helper()
	if format == "json" {
		var result validationResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.OK || len(result.Refusals) != 1 || len(result.Findings) != 0 {
			t.Fatal("semaphore refusal absent from JSON", out.String(), err)
		}
		f := result.Refusals[0]
		if f.Code != "semaphore" || f.Path != path || f.Advisory {
			t.Fatal("semaphore refusal lost its declaration", f)
		}
	} else {
		text := strings.Join(strings.Fields(out.String()), " ")
		for _, fact := range []string{path, "semaphores are not admitted", "resource requests and affinity", "repository mutex"} {
			if !strings.Contains(text, fact) {
				t.Fatal("semaphore refusal lacks remedy or declaration", fact, text)
			}
		}
	}
}
