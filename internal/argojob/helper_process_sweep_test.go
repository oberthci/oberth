package argojob

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Cancel exactly at the retry wait, after the completed nonempty scan.
type holdSweepDeadline struct {
	context.Context
	cancel context.CancelFunc
}

func (c holdSweepDeadline) Done() <-chan struct{} {
	c.cancel()
	return c.Context.Done()
}

func TestHoldProcessCompletedSweepRefusalStats(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deadline := holdSweepDeadline{Context: ctx, cancel: cancel}
	err := sweepHoldProcesses(deadline, func(context.Context) (string, error) {
		return "pid=42 state=D signal=sent", nil
	})
	failure := publicerr.Classify(err)
	if failure.Reason() != "hold processes remain" || failure.Detail != "pid=42 state=D signal=sent" || !strings.Contains(failure.Remedy(), "after they exit") {
		t.Fatal("completed nonempty scan lost its diagnosis or remedy", failure)
	}
	assertProcessRefusalStats(t, failure.Reason())
}

func TestHoldProcessIncompleteSweepRefusalStats(t *testing.T) {
	err := sweepHoldProcesses(t.Context(), func(context.Context) (string, error) {
		return "", io.ErrUnexpectedEOF
	})
	failure := publicerr.Classify(err)
	if failure.Reason() != "hold scan unavailable; retry resume" || !strings.Contains(failure.Remedy(), "procfs") {
		t.Fatal("incomplete scan claimed surviving processes", failure)
	}
	assertProcessRefusalStats(t, failure.Reason())
}

func assertProcessRefusalStats(t *testing.T, reason string) {
	t.Helper()
	r := stateport.Run{Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	var aggregate stateport.AssistStatsAccumulator
	if _, err := aggregate.Add(t.Context(), []stateport.AssistStatsRun{{Run: r, Audits: []stateport.AssistStatsAudit{{HoldAudit: stateport.HoldAudit{RefusalReason: reason}}}}}); err != nil {
		t.Fatal(err)
	}
	counts, _ := aggregate.Result()
	if len(counts.Refusals) != 1 || counts.Refusals[0].Reason != reason || counts.Refusals[0].Count != 1 || counts.Resumes != 0 {
		t.Fatal("process refusal changed statistics meaning", reason, counts)
	}
}

func TestHoldProcessExpiredScanDoesNotClaimSurvivors(t *testing.T) {
	for _, detail := range []string{"", "pid=42 state=D signal=sent"} {
		t.Run(detail, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := sweepHoldProcesses(ctx, func(context.Context) (string, error) {
				cancel()
				return detail, nil
			})
			failure := publicerr.Classify(err)
			if failure.Reason() != "hold scan unavailable; retry resume" || !strings.Contains(failure.Detail, "Last observation: "+detail) {
				t.Fatal("expired scan asserted fresh liveness evidence", failure)
			}
		})
	}
}
