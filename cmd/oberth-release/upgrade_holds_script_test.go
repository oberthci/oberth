package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The opt-in upgrade-holds proof's recipe tests run on the branch's own files
// through Go, without adding a trusted Python entry to hack/check.sh.
func TestUpgradeHoldsScriptContract(t *testing.T) {
	dir := filepath.Join("..", "..", "hack")
	// Child-process reads must also invalidate the test cache.
	for _, name := range []string{"upgrade-holds.py", "test_upgrade_holds.py"} {
		if _, err := os.ReadFile(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-m", "unittest", "discover", "-s", dir, "-p", "test_upgrade_holds.py")
	cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("upgrade holds script: %v\n%s", err, out)
	}
}
