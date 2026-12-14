package verifytest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestProductHandoffRequiresFile(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "oberth")
	if err := testwait.WriteExecutable(binary, []byte("check-private executable"), 0555); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_CLI", binary)
	// A handoff needs no source checkout, Go invocation or identity receipt.
	got, err := Product(t.Context(), "absent-checkout", "absent-scratch")
	if err != nil || got != binary {
		t.Fatalf("check handoff was not used: %q, %v", got, err)
	}
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if _, err := Product(t.Context(), "absent-checkout", "absent-scratch"); !os.IsNotExist(err) {
		t.Fatalf("missing handoff must refuse without rebuilding: %v", err)
	}
}

func TestStandaloneProductsArePrivate(t *testing.T) {
	t.Setenv("OBERTH_CLI", "")
	t.Setenv("GOFLAGS", "-p=2 -buildvcs=false")
	t.Setenv("GOWORK", "off")
	root, directory := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/product\n\ngo 1.26.10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	command := filepath.Join(root, "cmd/oberth")
	if err := os.MkdirAll(command, 0700); err != nil {
		t.Fatal(err)
	}
	var binaries []string
	for _, value := range []string{"first", "second"} {
		source := "package main\nimport \"fmt\"\nfunc main(){fmt.Print(\"" + value + "\")}\n"
		if err := os.WriteFile(filepath.Join(command, "main.go"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		binary, err := Product(t.Context(), root, directory)
		if err != nil {
			t.Fatal(err)
		}
		binaries = append(binaries, binary)
		if info, err := os.Stat(binary); err != nil || info.Mode().Perm() != 0555 {
			t.Fatal("private product is not immutable", info, err)
		}
		if output, err := exec.CommandContext(t.Context(), binary).CombinedOutput(); err != nil || string(output) != value {
			t.Fatalf("private build did not use current inputs: %v: %s", err, output)
		}
	}
	if binaries[0] == binaries[1] {
		t.Fatal("standalone invocations shared a binary")
	}
}
