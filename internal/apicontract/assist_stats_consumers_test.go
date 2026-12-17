package apicontract_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Search tracked consumers, including fixtures, browser tests and guidance.
// Historical reports are evidence rather than executable consumers.
func TestAssistStatsRemovedFieldsHaveNoConsumers(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "git", "ls-files", "-z")
	cmd.Dir = root
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"unknown " + "savings", "reruns_" + "avoided", "Reruns" + "Avoided", "Reruns " + "avoided", "reruns " + "avoided"}
	for _, suffix := range []string{"seconds", "resumes", "unknown", "methods", "unknown_reasons"} {
		forbidden = append(forbidden, "time_"+"saved_"+suffix)
	}
	forbidden = append(forbidden, "holds_with_repair_"+"attempt", "HoldsWithRepair"+"Attempt", "repair_"+"attempted", "Repair"+"Attempted", "Holds with a repair"+" attempt", "Repair "+"attempted")
	forbidden = append(forbidden, "median_"+"time_"+"saved_seconds", "Time"+"Saved", "time"+"Saved")
	for _, name := range strings.Split(string(raw), "\x00") {
		if name == "" || strings.HasPrefix(name, "out/") {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		assertStatsConsumerText(t, name, string(body), forbidden)
	}
}

func assertStatsConsumerText(t *testing.T, name, body string, forbidden []string) {
	t.Helper()
	for line, text := range strings.Split(body, "\n") {
		for _, field := range forbidden {
			if strings.Contains(text, field) {
				t.Errorf("%s:%d: removed statistics consumer %q", name, line+1, field)
			}
		}
	}
}
