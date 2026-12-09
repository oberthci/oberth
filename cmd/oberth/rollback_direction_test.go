package main

import (
	"strings"
	"testing"
)

func TestRollbackDryRunNamesTheReleaseItReturnsTo(t *testing.T) {
	t.Parallel()
	f := signedMaintenanceFixture(t)
	upgradeSignedFixture(t, &f)
	app, out, diagnostic := f.rollbackApplication(t)
	if code := app.run(t.Context(), []string{"rollback", "--dry-run"}); code != 0 {
		t.Fatal("rollback review failed", code, diagnostic)
	}
	if !strings.Contains(out.String(), "Rollback: v0.30.25 -> v0.30.24\n") {
		t.Fatal("rollback destination is missing or reversed", out)
	}
}
