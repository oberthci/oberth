package gitcache_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

//nolint:gochecknoglobals // Fault injection processes load independent copies of one compiled library.
var nativeFaultImage = nativeFaultBuilder()

// Git fixtures may replace PATH before the first fault injection.
func nativeFaultBuilder() func() ([]byte, error) {
	compiler, lookupErr := exec.LookPath("cc")
	return sync.OnceValues(func() ([]byte, error) {
		if lookupErr != nil {
			return nil, lookupErr
		}
		return compileNativeFault(compiler)
	})
}

func compileNativeFault(compiler string) ([]byte, error) {
	directory, err := os.MkdirTemp(os.Getenv("GOTMPDIR"), "oberth-native-test-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(directory) }()
	library := filepath.Join(directory, "fault.so")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, compiler, "-shared", "-fPIC", "-O2", "-o", library, "testdata/fault.c", "-ldl")
	if raw, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("compile native kill fixture: %w: %s", err, raw)
	}
	return os.ReadFile(library)
}

func TestNativeFixtureUsesInitialCompiler(t *testing.T) {
	dir := t.TempDir()
	compiler := filepath.Join(dir, "cc")
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do if [ \"$1\" = -o ]; then printf fixture > \"$2\"; exit; fi; shift; done\nexit 1\n"
	if err := testwait.WriteExecutable(compiler, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	build := nativeFaultBuilder()
	t.Setenv("PATH", t.TempDir())
	image, err := build()
	if err != nil || string(image) != "fixture" {
		t.Fatalf("compiler captured before PATH changed: %q, %v", image, err)
	}
}
