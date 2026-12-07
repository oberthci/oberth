package stateport_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistCycleOpenDecision(t *testing.T) {
	for _, outcome := range []string{"open", "abandoned", "expired", "canceled", "lost", "unknown", "passed", "failed"} {
		for _, finished := range []bool{false, true} {
			c := model.AssistCycle{Outcome: outcome}
			if finished {
				c.FinishedAt = new(time.Unix(1, 0))
			}
			err := stateport.CheckAssistCycleOpen(c)
			if (err == nil) != (outcome == "open" && !finished) {
				t.Fatal(outcome, finished, err)
			}
			if err != nil {
				p := publicerr.Classify(err)
				if p.Code() != publicerr.Conflict || p.Reason() != "hold cycle closed" || p.Remedy() != model.HoldGoneRemedy {
					t.Fatal("closed cycle lost its shared refusal", p)
				}
			}
		}
	}
}
