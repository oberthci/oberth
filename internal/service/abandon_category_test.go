package service_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAbandonCategoryRequiredBeforeEffects(t *testing.T) {
	for _, category := range []string{"", "unknown", "Outside-container", "logs\n", "guidance "} {
		t.Run(category, func(t *testing.T) {
			f := heldFixture(t)
			before := len(f.store.native.Audits())
			call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Category: category})
			if err == nil {
				_, err = call(t.Context())
			}
			if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidInput {
				t.Fatal("invalid category accepted", err)
			}
			if len(f.store.native.Audits()) != before || f.store.Calls()["Assist"] != 0 {
				t.Fatal("invalid category had effects")
			}
		})
	}
}

func TestAbandonReasonBounded(t *testing.T) {
	for _, reason := range []string{strings.Repeat("a", 41), strings.Repeat("界", 41), "line\nbreak"} {
		f := heldFixture(t)
		call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Category: "other", Reason: reason})
		if err == nil {
			_, err = call(t.Context())
		}
		if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidInput || f.store.Calls()["Assist"] != 0 {
			t.Fatal("unbounded reason accepted", err)
		}
	}
}

func TestAbandonCategoriesAuditedAndCounted(t *testing.T) {
	for _, category := range []string{"outside-container", "logs", "refused", "deadline", "guidance", "infra", "other", "go-on"} {
		t.Run(category, func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.CreatedAt = at().Add(-time.Hour)
			f.store.native.SeedRun(r)
			reason := strings.Repeat("界", 40)
			call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Category: category, Reason: reason})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
			checkAbandonAudit(t, f, stateport.HoldAudit{Category: category, Reason: reason})
			stats, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{View: "full"})
			got, err := execute(t.Context(), stats, err)
			if err != nil {
				t.Fatal(err)
			}
			bucket := category
			if category == "other" {
				bucket += ": " + reason
			}
			want := []model.AssistReasonCount{{Reason: bucket, Count: 1}}
			if !reflect.DeepEqual(got.Totals.ReleaseReasons, want) || !reflect.DeepEqual(got.Repositories[0].ReleaseReasons, want) {
				t.Fatal("abandon stats missing", got)
			}
			checkSummaryReleaseReason(t, f, category)
		})
	}
}

func checkAbandonAudit(t *testing.T, f *fixture, want stateport.HoldAudit) {
	t.Helper()
	for _, row := range f.store.native.Audits() {
		var a stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &a) != nil || a.Cycle == nil || a.Cycle.Operation != "abandon" {
			continue
		}
		if a.Category != want.Category || a.Reason != want.Reason {
			t.Fatal("category or reason missing from audit", row.Details)
		}
		return
	}
	t.Fatal("abandon audit missing")
}

// The default view folds the free text of "other" into one row.
func checkSummaryReleaseReason(t *testing.T, f *fixture, category string) {
	t.Helper()
	stats, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{})
	got, err := execute(t.Context(), stats, err)
	if err != nil {
		t.Fatal(err)
	}
	if want := []model.AssistReasonCount{{Reason: category, Count: 1}}; !reflect.DeepEqual(got.Totals.ReleaseReasons, want) {
		t.Fatal("summary release reasons", got.Totals.ReleaseReasons)
	}
}
