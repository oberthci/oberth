// Package agent_test exercises the instruction and verified fetch contracts.
// Spec: docs/plans/c12-agent-client.md#inspections
package agent_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Covers: REQ-C12-001
func TestAgentRegistrationContract(t *testing.T) {
	runAgentContracts(t, "test_guidance")
}

// Covers: REQ-C12-003
func TestAtomicCliInstallationContract(t *testing.T) {
	runAgentContracts(t, "test_fetch_install")
}

func TestAgentClientContract(t *testing.T) {
	runAgentContracts(t, "test_fetch", "test_fetch_support", "test_portability")
}

func TestRunBoxContract(t *testing.T) {
	runAgentContracts(t, "test_run_box")
}

func runAgentContracts(t *testing.T, modules ...string) {
	t.Helper()
	trackInputs(t)
	// The relocated contract reruns the fetch suite within its own three-minute bound.
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	binary := os.Getenv("OBERTH_CLI")
	if binary != "" {
		if _, err := os.Stat(binary); err != nil {
			t.Fatalf("shared CLI: %v", err)
		}
	} else {
		binary = filepath.Join(t.TempDir(), "oberth")
		build := exec.CommandContext(ctx, "go", "build", "-p=1", "-o", binary, "./cmd/oberth")
		build.Dir = ".."
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build real command table: %v\n%s", err, out)
		}
	}
	args := append([]string{"-m", "unittest", "-v"}, modules...)
	cmd := exec.CommandContext(ctx, "python3", args...)
	cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir(), "OBERTH_CLI="+binary)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("agent contracts: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if summary := lines[len(lines)-1]; strings.Contains(summary, "skipped=") {
		t.Log(summary)
	}
}

func TestAgentRejectsMissingSharedCLI(t *testing.T) {
	directory := t.TempDir()
	missing, marker := filepath.Join(directory, "absent-cli"), filepath.Join(directory, "build-called")
	fakeGo := "#!/bin/sh\n: > \"$AGENT_BUILD_MARKER\"\nexit 97\n"
	if err := os.WriteFile(filepath.Join(directory, "go"), []byte(fakeGo), 0755); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), binary, "-test.run=^TestAgentRegistrationContract$")
	command.Env = append(os.Environ(), "OBERTH_CLI="+missing, "AGENT_BUILD_MARKER="+marker,
		"PATH="+directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "shared CLI: stat "+missing) {
		t.Fatalf("missing shared CLI did not refuse before the consumer: %v\n%s", err, output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("missing shared CLI triggered a fallback build", err)
	}
}

func trackInputs(t *testing.T) {
	t.Helper()
	if _, err := os.ReadFile("../docs/operations.md"); err != nil {
		t.Fatal(err)
	}
	// Child-process file reads must also invalidate the test cache.
	for _, root := range []string{".", "../cmd/oberth", "../internal/client", "../internal/apicontract", "../hack/test_docs.py", "../internal/api", "../internal/model/testdata/event-kinds.golden", "../internal/app/resume.go", "../internal/nativebinding/resume.go", "../internal/admissioncontract/plan.go", "../internal/app/messages.go", "../internal/stepmodel", "../internal/releaseverify/origin.go", "../hack/release-origin.py", "../internal/workflowpolicy/release-version.pattern"} {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "__pycache__" {
					return filepath.SkipDir
				}
				return nil
			}
			_, err = os.ReadFile(path)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Include the owner pin, including its unprovisioned contents, in the cache.
	if _, err := os.ReadFile("../internal/releaseverify/release-cosign.pub"); err != nil {
		t.Fatal(err)
	}
}
