package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsHonestNamesAndNoticeSplit(t *testing.T) {
	text := holdStatsRows(model.AssistStatsCounts{MinutesNotRepeated: new(30.0), HoldsNotPickedUpTold: 3, HoldsNotPickedUpUntold: 1}, false)
	for _, want := range []string{"Notice returned to an agent: 3", "Notice returned to nobody: 1", "Holds with an exec, patch or resume: 0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "Minutes not repeated:") && (!strings.Contains(line, "upper bound") || !strings.Contains(line, "each resumed run needs a clean run")) {
			t.Fatal(line)
		}
	}
}
