package installer_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestRollbackHintDirection(t *testing.T) {
	f, m := rollbackTargetFixture(t)
	record := readUpgradeRecord(t, f)
	before := len(f.charts.Applies)
	lines, err := m.RollbackReview()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{
		fmt.Sprintf("Rollback: %s -> %s", record.TargetVersion, record.Source.Version),
		fmt.Sprintf("Source: %s; revision %d; schema %d", record.TargetVersion, record.TargetRevision, record.TargetSchema),
		fmt.Sprintf("Target: %s; revision %d; schema %d", record.Source.Version, record.Source.Number, record.Options.Schema),
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	if len(f.charts.Applies) != before {
		t.Fatal("review applied chart")
	}
}
