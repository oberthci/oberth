package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLaterStartupAbsenceSettlementRequiresWrite(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	n.CreateError = errors.New("create reply lost")
	out, err := s.Deliver(t.Context(), f.gate(t, s))
	landedOK(t, err)
	if out.Outcomes[0].State != "accepted" || !strings.Contains(strings.Join(out.Lines(), " "), "After this run settles, push a new commit with -o oberth.run=1.") || strings.Contains(strings.Join(out.Lines(), " "), "restart to recover") {
		t.Fatal("unknown create lost its actionable answer", out.Lines())
	}
	landedOK(t, s.Close(t.Context()))
	writeErr := errors.New("cannot save absence")
	f.runs.BeforeFail = func(context.Context, string) error { return writeErr }
	row, err := rv2Restart(t, f)
	if !errors.Is(err, writeErr) || row.Status != stepmodel.RunQueued || n.Posts != 1 || n.Gets != 2 {
		t.Fatal("failed settlement write did not block startup", row, err, n.Posts, n.Gets)
	}
	f.runs.BeforeFail = nil
	row, err = rv2Restart(t, f)
	landedOK(t, err)
	checkLaterCreateSettlement(t, row)
	if n.Posts != 1 || n.Gets != 3 {
		t.Fatal("settlement posted again or repeated a lookup", n.Posts, n.Gets)
	}
}

func checkLaterCreateSettlement(t *testing.T, row stateport.Run) {
	t.Helper()
	if row.Status != stepmodel.RunFailed || row.DisplayReason != stateport.ReasonCreateRefused || row.Detail != "create reply lost" || row.FinishedAt == nil {
		t.Fatal("later confirmed absence lost the original diagnostic", row)
	}
}
