package argojob

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

const generatorRemedy = "For /work/src outputs: cat f > f.tmp && mv f.tmp f; then rerun the generator in this hold."

func TestHeldGeneratorPermissionRemedyAndRepair(t *testing.T) {
	f, h, root := heldGeneratorFixture(t)
	command := append(holdOperation(h, "exec", "generator-failure"), "--", "python3", "generate.py")
	result, err := f.e.relayHold(t.Context(), h, command, DefaultExecOutput)
	if err != nil || result.ExitCode != 1 || !strings.Contains(result.Stderr, "PermissionError") || result.Remedy != generatorRemedy {
		t.Fatal("generator permission failure lost its remedy", result, err)
	}
	if len(result.Remedy) > 120 {
		t.Fatal("exec remedy exceeds message budget", result.Remedy)
	}
	command = append(holdOperation(h, "exec", "documented-repair"), "--")
	result, err = f.e.relayHold(t.Context(), h, append(command, documentedGeneratorArgv(t)...), DefaultExecOutput)
	if err != nil || result.ExitCode != 0 || result.Remedy != "" {
		t.Fatal("documented regeneration failed", result, err)
	}
	if _, err = os.Stat(filepath.Join(root, "index.json.tmp")); !os.IsNotExist(err) {
		t.Fatal("sibling temporary file survived repair", err)
	}
	checkRegeneratedPatch(t, f, h)
}

func heldGeneratorFixture(t *testing.T) (*patchFixture, model.LiveHold, string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user to exercise file write permissions")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatal("generator fixture requires python3", err)
	}
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{
		"index.json":  "stale\n",
		"generate.py": "from pathlib import Path\nPath('index.json').write_text('fresh\\n')\n",
	})
	archive, manifest := f.deliver(t, "a")
	h, root := f.hold(t, "a", archive, manifest)
	target := filepath.Join(root, "index.json")
	if err := os.Chmod(target, 0444); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0444 {
		t.Fatal("fixture did not preserve read-only source mode", info, err)
	}
	owner := f.pods.owners["a"]
	owner.runtime.start = func(argv []string) (*inspection, error) {
		// Match the Pod's source working directory without changing the test process.
		return startInspection(append([]string{"sh", "-c", `umask 022 && cd "$1" && shift && exec "$@"`, "sh", root}, argv...))
	}
	return f, h, root
}

func checkRegeneratedPatch(t *testing.T, f *patchFixture, h model.LiveHold) {
	t.Helper()
	if err := f.fold(t, h); err != nil {
		t.Fatal("regenerated source could not be captured", err)
	}
	err := f.e.patches.With(t.Context(), h.RunID, func(s *assistpatch.State, _ bool) error {
		if string(s.Overlay["index.json"].Data) != "fresh\n" || !bytes.Contains(s.Patch, []byte("+fresh\n")) || !bytes.Contains(s.Patch, []byte("-stale\n")) {
			t.Fatal("captured patch lost regenerated tracked file", string(s.Patch))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	owner := f.pods.owners[h.PodName]
	_, frame, _, _ := owner.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: h.Generation, OperationID: "resume", Op: "rerun"})
	if frame.Type != "rerunning" || len(owner.dispatch) != 1 {
		t.Fatal("regenerated source refused resume", frame)
	}
}

func documentedGeneratorArgv(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../api/skills/oberth-ci/references/fix-resume.md")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "`run_hold_exec ") || !strings.Contains(line, "generate.py") {
			continue
		}
		var q struct{ Argv []string }
		if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(line, "`run_hold_exec "), "`.")), &q); err != nil {
			t.Fatal("invalid documented generator call", err)
		}
		return q.Argv
	}
	t.Fatal("missing worked regeneration example")
	return nil
}
