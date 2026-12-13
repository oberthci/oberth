package argojob_test

import (
	"strings"
	"testing"
)

func TestLargeGeneratedRepairResumes(t *testing.T) {
	before, fixed := map[string]string{}, map[string]string{}
	for name, size := range map[string]int{"generated/large.txt": 5 << 20, "generated/small.txt": 2 << 20} {
		before[name] = strings.Repeat(strings.Repeat("x", 63)+"\n", size/64)
		fixed[name] = "y" + before[name][1:]
	}
	p := restartPatchFiles(t, before, fixed)
	if p.live.dispatches != 1 {
		t.Fatal("large generated repair did not resume exactly once", p.live.dispatches)
	}
}
