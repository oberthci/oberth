package installer_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestUpgradeReviewNamesOnlyChangedLiveSchema(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ from, to int }{{1, 1}, {1, 2}, {8, 9}, {10, 11}, {11, 11}} {
		for _, noBackup := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d_to_%d/no_backup_%t", tc.from, tc.to, noBackup), func(t *testing.T) {
				t.Parallel()
				assertUpgradeSchemaReview(t, tc.from, tc.to, noBackup)
			})
		}
	}
}

func assertUpgradeSchemaReview(t *testing.T, from, to int, noBackup bool) {
	t.Helper()
	f, m := maintenanceFixture(t)
	m.Options.Schema = from
	target := loadFixture(t, releaseFor(t, "v0.30.25", to))
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: noBackup})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	var schema []string
	for _, line := range p.Plan.Review() {
		if strings.HasPrefix(line, "Schema:") {
			schema = append(schema, line)
		}
	}
	if from == to {
		if len(schema) != 0 {
			t.Fatal("same-schema upgrade added a warning", schema)
		}
		return
	}
	want := fmt.Sprintf("Schema: %d -> %d (no rollback below %d; take a volume copy first)", from, to, to)
	if len(schema) != 1 || schema[0] != want || len(schema[0]) > 80 {
		t.Fatal("schema transition or recovery guidance is missing from compact review", schema)
	}
}
