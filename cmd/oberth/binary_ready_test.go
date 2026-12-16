package main

import (
	"os"
	"os/exec"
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
