package app_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestReleaseRefusalNamesTagAction(t *testing.T) {
	for _, change := range []string{"failed cancellation", "scan limit", "unknown selector"} {
		t.Run(change, func(t *testing.T) {
			facts, err := app.VerifiedReleaseFacts(t.Context(), releaseRequest(), workflowpolicy.ReleaseFile, releaseGuidanceHistory(change))
			if facts.BuildStatus != "" {
				t.Fatal("refused evidence supplied build facts", facts)
			}
			assertTagGuidance(t, err, change)
		})
	}
}

func releaseGuidanceHistory(change string) releaseHistory {
	h := buildHistory()
	newer := h[0].Clone()
	newer.ID, newer.Sequence = "newer", 2
	switch change {
	case "failed cancellation":
		newer.Status = stepmodel.RunCancelled
	case "unknown selector":
		newer.Admission.SelectedFile = ""
	case "scan limit":
		h = nil
		for i := 401; i > 1; i-- {
			row := newer.Clone()
			row.Sequence = int64(i)
			row.Origin.RequestedFile = ".oberth/other.yaml"
			h = append(h, row)
		}
		return h
	}
	return append(releaseHistory{newer}, h...)
}

func assertTagGuidance(t *testing.T, err error, change string) {
	t.Helper()
	var refusal *app.Refusal
	if !errors.As(err, &refusal) {
		t.Fatal("expected tag refusal", err)
	}
	var public *publicerr.Error
	if !errors.As(err, &public) {
		t.Fatal("missing public refusal", err)
	}
	for _, text := range []string{err.Error(), public.Error()} {
		if strings.Contains(text, "promotion") || !strings.Contains(text, "tag") {
			t.Fatal("tag refusal used another action", text)
		}
	}
	if !strings.Contains(refusal.Reason(), "tag") || publicerr.CheckMessage(refusal.Reason(), 40) != nil {
		t.Fatal("reason lost bounded tag action", refusal.Reason())
	}
	if change == "unknown selector" && !strings.Contains(err.Error(), "\n  fix: ") {
		t.Fatal("missing selector refusal lacks remedy line", err)
	}
}
