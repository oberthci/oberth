package store

import (
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func BenchmarkDeliveryDatesBatchReleases(b *testing.B) {
	for _, n := range []int{1000, 2000, 5000} {
		for _, mode := range []string{"issues", "uncertain", "one issue", "one issue uncertain"} {
			b.Run(fmt.Sprintf("%s/%d", mode, n), func(b *testing.B) {
				promotions, receipts := batchReleaseBenchmarkFixture(n, mode)
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					if len(deliveryDates(promotions, receipts)["origin/team/app"]) == 0 {
						b.Fatal("missing delivery dates")
					}
				}
			})
		}
	}
}

func batchReleaseBenchmarkFixture(n int, mode string) (map[string]*deliveryPromotion, map[string]deliveryReceipt) {
	promotions, receipts := map[string]*deliveryPromotion{}, map[string]deliveryReceipt{}
	const repo, target = "origin/team/app", "refs/heads/main"
	previous := "base"
	for i := 1; i <= n; i++ {
		sha := fmt.Sprintf("%040d", i)
		p := &deliveryPromotion{repo: repo, id: fmt.Sprint("p", i), ref: fmt.Sprintf("refs/heads/fix/%d-topic", i), target: target, result: sha, base: previous, source: sha, created: sql.NullFloat64{Float64: float64(i), Valid: true}}
		if (mode == "uncertain" || mode == "one issue uncertain") && i%5 == 0 {
			p.batchUncertain = true
		} else if mode == "issues" || mode == "uncertain" || i == 1 {
			p.issues = []int64{int64(i)}
			p.issueCommits = map[int64][]string{int64(i): {sha}}
		}
		promotions[p.id] = p
		receipts["land"+p.id] = deliveryReceipt{promotion: p.id, ref: target, commit: sha, at: time.Unix(int64(i), 0)}
		if i%10 == 0 {
			receipts["release"+p.id] = deliveryReceipt{repo: repo, release: sha, tag: fmt.Sprintf("v1.0.%d", i), at: time.Unix(int64(i), 0)}
		}
		previous = sha
	}
	return promotions, receipts
}
