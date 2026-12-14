package controllertest

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestFixtureRetainsCompilerFailureForEveryCaller(t *testing.T) {
	t.Parallel()
	module := t.TempDir()
	controller := filepath.Join(module, "workflow", "controller")
	if err := os.MkdirAll(controller, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module fixture\n\ngo 1.26.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(controller, "input.go")
	if err := os.WriteFile(source, []byte("package controller\nvar _ = compilerOutputMustSurvive\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := New(nil)
	t.Cleanup(func() {
		if err := fixture.Close(); err != nil {
			t.Error(err)
		}
	})
	_, first := fixture.compilation(t.Context(), module)
	if first == nil || !strings.Contains(first.Error(), "undefined: compilerOutputMustSurvive") {
		t.Fatalf("expected compiler diagnostic, got %v", first)
	}
	if err := os.WriteFile(source, []byte("package controller\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var callers sync.WaitGroup
	results := make([]error, 8)
	for index := range results {
		callers.Go(func() {
			_, results[index] = fixture.compilation(t.Context(), module)
		})
	}
	callers.Wait()
	for index, err := range results {
		if !errors.Is(err, first) || err.Error() != first.Error() {
			t.Errorf("caller %d lost the original compiler failure: %v", index, err)
		}
	}
}

func TestFixtureCompilationReusesIdenticalSourceAcrossDirectories(t *testing.T) {
	t.Parallel()
	module := t.TempDir()
	controller := filepath.Join(module, "workflow", "controller")
	if err := os.MkdirAll(controller, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module fixture\n\ngo 1.26.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(controller, "controller_test.go"), []byte("package controller\nimport \"testing\"\nfunc TestController(t *testing.T) {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var digests [2][sha256.Size]byte
	for index := range digests {
		fixture := New(nil)
		t.Cleanup(func() {
			if err := fixture.Close(); err != nil {
				t.Error(err)
			}
		})
		binary, err := fixture.compilation(t.Context(), module)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		digests[index] = sha256.Sum256(raw)
	}
	if digests[0] != digests[1] {
		t.Fatal("private source directories prevented identical controller compilation")
	}
}

func TestPackageHandoffDoesNotCompileAndKeepsControllerData(t *testing.T) {
	module := t.TempDir()
	data := filepath.Join(module, "workflow", "controller", "testdata")
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "case.yaml"), []byte("controller data"), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "controller.test")
	if err := os.WriteFile(binary, []byte("prepared program"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_CONTROLLER_TEST", binary)
	fixture := Package("internal/argojob")
	t.Cleanup(func() {
		if err := fixture.Close(); err != nil {
			t.Error(err)
		}
	})
	got, err := fixture.compilation(t.Context(), module)
	if err != nil || got != binary {
		t.Fatalf("prepared controller was compiled again: %q, %v", got, err)
	}
	raw, err := os.ReadFile(filepath.Join(fixture.directory, "native", "workflow", "controller", "testdata", "case.yaml"))
	if err != nil || string(raw) != "controller data" {
		t.Fatalf("controller working directory lost its fixture data: %q, %v", raw, err)
	}
}

func TestPrepareHonorsCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Prepare(ctx, t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled preparation continued: %v", err)
	}
}
