package service_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveHoldReadsReuseCutoffWithinMinute(t *testing.T) {
	f := heldFixture(t)
	var clock atomic.Int64
	clock.Store(at().Add(5 * time.Second).UnixNano())
	f.c.Now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	reads := &reviewRunReads{RunStore: f.store}
	f.c.Runs = reads
	f.restart(t)
	keys := []string{}
	for _, seconds := range []int{5, 15, 65} {
		clock.Store(at().Add(time.Duration(seconds) * time.Second).UnixNano())
		call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true})
		counts, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		assertHeldCounts(t, counts, 1)
		key, err := json.Marshal(reads.filters[len(reads.filters)-1])
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, string(key))
	}
	if keys[0] != keys[1] || keys[1] == keys[2] {
		t.Fatal("held polls must share a cache key within a minute and advance at the next minute")
	}
}

func TestRoundedCandidateWindowKeepsExactExpiry(t *testing.T) {
	f := heldFixture(t)
	now := at().Add(30 * time.Second)
	f.c.Now = func() time.Time { return now }
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunFailed
	r.FinishedAt = new(now.Add(-admissioncontract.MaxHoldTTL - time.Minute - time.Nanosecond))
	f.store.native.SeedRun(r)
	f.restart(t)
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true})
	counts, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	assertHeldCounts(t, counts, 0)
	list, listErr := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{View: "held"})
	page, listErr := execute(t.Context(), list, listErr)
	if listErr != nil || len(page.Runs) != 0 {
		t.Fatal("minute rounding extended live-hold eligibility", page, listErr)
	}
}
