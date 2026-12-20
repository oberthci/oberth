package main

import (
	"fmt"

	"github.com/oberthci/oberth/internal/apicontract"
)

// renderEventLines prints owned CI facts with their next command.
func (a application) renderEventLines(page apicontract.EventResult) error {
	for _, e := range page.Events {
		if _, err := fmt.Fprintf(a.out, "%s; next: %s\n", e.Summary, eventNextText(e.NextCommand)); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(a.out, "next_after_id: %d\n", page.NextAfterID)
	return err
}
