package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// renderEventLines prints owned CI facts with their next command.
func (a application) renderEventLines(page apicontract.EventResult) error {
	for _, e := range page.Events {
		next := eventNextText(e.NextCommand)
		if e.Kind == string(model.EventRunFinished) {
			// A finished run has one next command; run get prints the same one.
			next = nextStepText(e.NextCommand)
		}
		if _, err := fmt.Fprintf(a.out, "%s; next: %s\n", eventLineSummary(e), next); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(a.out, "next_after_id: %d\n", page.NextAfterID)
	return err
}

func eventLineSummary(e model.AgentEvent) string {
	if e.Kind != string(model.EventRunHeld) {
		return e.Summary
	}
	var hold model.HeldNotice
	if json.Unmarshal(e.Data, &hold) != nil || hold.Blocked() || hold.OpenBy.IsZero() {
		return e.Summary
	}
	suffix := "; open by " + hold.OpenBy.UTC().Format(time.RFC3339)
	if strings.HasSuffix(e.Summary, suffix) {
		return e.Summary
	}
	return e.Summary + suffix
}
