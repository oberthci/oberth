package client

import (
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestHintR2OldWireReasonKeepsWarning(t *testing.T) {
	now := fake.NewClock().Now()
	page := footerPage(now)
	page.Runs[0].Status = stepmodel.RunPassed
	page.Runs[0].DisplayReason = "passed before patch; not predictive"
	row := string(footerRows(page, nil, now))
	if !strings.Contains(row, `"color":"status-metadata"`) || !strings.Contains(row, "assisted; patch was not checked by every step") || strings.Contains(row, "passed before patch; not predictive") {
		t.Fatal(row)
	}
	if notEvidence(page.Runs[0]) != "passed before patch; not predictive" {
		t.Fatal("wire classifier changed")
	}
}
