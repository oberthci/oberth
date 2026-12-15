package agent_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestAgentClientSharesFixtureAcrossParallelModules(t *testing.T) {
	directory := t.TempDir()
	builds, modules := filepath.Join(directory, "builds"), filepath.Join(directory, "modules")
	for name, script := range map[string]string{
		"go":      "#!/bin/sh\nprintf 'build\\n' >> \"$AGENT_BUILD_LOG\"\n: > \"$4\"\n",
		"python3": "#!/bin/sh\n[ \"$#\" = 4 ] || exit 98\nprintf '%s\\n' \"$4\" >> \"$AGENT_MODULE_LOG\"\n[ -f \"$OBERTH_CLI\" ]\n",
	} {
		if err := testwait.WriteExecutable(filepath.Join(directory, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), binary, "-test.v", "-test.run=^TestAgentClientContract$", "-test.parallel=3")
	command.Env = append(os.Environ(), "OBERTH_CLI=", "AGENT_BUILD_LOG="+builds, "AGENT_MODULE_LOG="+modules,
		"PATH="+directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("parallel module runner: %v\n%s", err, output)
	}
	if data, err := os.ReadFile(builds); err != nil || string(data) != "build\n" {
		t.Fatalf("fixture must build exactly once: %q, %v", data, err)
	}
	data, err := os.ReadFile(modules)
	if err != nil {
		t.Fatal(err)
	}
	assertParallelContractModules(t, output, data)
}

func assertParallelContractModules(t *testing.T, output, data []byte) {
	t.Helper()
	if len(strings.Fields(string(data))) != 3 {
		t.Fatalf("unexpected module invocations: %q", data)
	}
	firstContinue, lastPause := len(output), -1
	for _, module := range []string{"test_fetch", "test_fetch_support", "test_portability"} {
		if strings.Count("\n"+string(data), "\n"+module+"\n") != 1 {
			t.Fatalf("module must run once: %s in %q", module, data)
		}
		name := "TestAgentClientContract/" + module + "\n"
		pause := strings.Index(string(output), "=== PAUSE "+name)
		cont := strings.Index(string(output), "=== CONT  "+name)
		if pause < 0 || cont < 0 {
			t.Fatalf("module must be parallel: %s\n%s", module, output)
		}
		lastPause = max(lastPause, pause)
		firstContinue = min(firstContinue, cont)
	}
	if lastPause > firstContinue {
		t.Fatalf("all modules must be ready before any continues:\n%s", output)
	}
}
