package contracttest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkBannerOfferWindow(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	reader := f.Port.(interface {
		AssistBanner(context.Context, stateport.HoldAction) (model.AssistCycle, string, error)
	})
	for _, count := range []int{63, 64, 65, 66} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			q := cycleIntent(r, "build", int64(count))
			writeCycle(t, f, "operator", q)
			offer := cycleIntent(r, "build", int64(count))
			offer.Kind, offer.Cycle.Operation, offer.Argv, offer.TimeoutS = "offer", "offer", nil, 0
			writeCycle(t, f, "", offer)
			receipt := q
			receipt.Argv, receipt.TimeoutS = nil, 0
			receipt.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Cycle.NativeUID, Generation: q.Cycle.Generation, Exit: new(0), ExecSHA256: q.Audit("").ArgvSHA256}
			for i := 1; i < count; i++ {
				writeCycle(t, f, "operator", receipt)
			}
			offer.Cycle.Outcome = "expired"
			writeCycle(t, f, "", offer)
			_, banner, err := reader.AssistBanner(t.Context(), q)
			mustRun(t, err)
			if strings.Contains(banner, "additional audit entries omitted") != (count > stateport.MaxAssistLogAudits) {
				t.Fatal("offer rows changed the audit truncation claim", count, banner)
			}
			if count <= stateport.MaxAssistLogAudits && !strings.Contains(banner, "-> exit 0") {
				t.Fatal("offer rows displaced the command or its receipt", count, banner)
			}
		})
	}
}
