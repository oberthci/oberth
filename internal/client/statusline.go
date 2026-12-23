package client

import (
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

// RunStatusLine renders the bridge's run box rows as plain text for host commands.
func RunStatusLine(page apicontract.RunPage, now time.Time) string {
	if len(page.Runs) == 0 {
		return "Oberth: no runs"
	}
	if !page.ServerTime.IsZero() {
		now = page.ServerTime
	}
	rows := []string{"Oberth"}
	for _, run := range page.Runs {
		row, _ := footerRun(run, page.Runs, now)
		if reason := notEvidence(run); reason != "" {
			row += "  " + apicontract.HumanReason(reason)
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}
