package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposedBinaryReadyBeforeTests(t *testing.T) {
	if os.Getenv("OBERTH_TEST_COMPOSED_BINARY_READY") == "1" {
		checkComposedBinaryReady(t)
		return
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), binary, "-test.run=^TestComposedBinaryReadyBeforeTests$", "-test.timeout=30s")
	command.Env = append(os.Environ(), "OBERTH_TEST_COMPOSED_BINARY_READY=1", "PATH=")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("fresh suite did not prepare the shared product without Go: %v\n%s", err, output)
	}
	command = exec.CommandContext(t.Context(), binary, "-test.list=^TestComposedBinaryReadyBeforeTests$")
	command.Env = append(os.Environ(), "PATH=", "OBERTH_CLI="+filepath.Join(t.TempDir(), "missing"))
	if output, err := command.CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "TestComposedBinaryReadyBeforeTests" {
		t.Fatalf("test listing required a product fixture: %v\n%s", err, output)
	}
}

func checkComposedBinaryReady(t *testing.T) {
	t.Helper()
	if cliBinary.path == "" || cliBinary.path != os.Getenv("OBERTH_CLI") {
		t.Fatal("shared product must be prepared and inherited before tests start")
	}
	want := cliBinary.path
	t.Setenv("PATH", "")
	for range 2 {
		if got := composeBinary(t); got != want {
			t.Fatal("composed tests did not reuse the prepared product", got)
		}
	}
}
