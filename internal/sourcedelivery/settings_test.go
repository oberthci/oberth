package sourcedelivery

import (
	"testing"

	"github.com/oberthci/oberth/internal/runtimeconfig"
)

func TestSourceSizingDerivesOneConsistentTuple(t *testing.T) {
	for _, tc := range []struct {
		runs int
		want Budgets
	}{{4, Budgets{1, 3, 2, 32, 16}}, {30, Budgets{2, 6, 4, 34, 16}}, {100, Budgets{7, 21, 14, 114, 16}}} {
		got, err := ResolveSettings(&runtimeconfig.Capacity{ConcurrentRuns: tc.runs})
		if err != nil || got != tc.want {
			t.Fatal(tc.runs, got, err)
		}
	}
}

func TestSourceSizingKeepsEveryLimitUseful(t *testing.T) {
	for runs := 1; runs <= 100; runs++ {
		got, err := ResolveSettings(&runtimeconfig.Capacity{ConcurrentRuns: runs})
		if err != nil || got.Transfers < 2*got.Exports || got.Archives != got.Transfers+got.Exports || got.Auth < runs+got.Transfers || got.WorkflowWaiters != 16 {
			t.Fatal("source limits throttle one another", runs, got, err)
		}
		if _, err := ResolveBudgets(&got); err != nil {
			t.Fatal("derived tuple exceeds bounds", runs, got, err)
		}
	}
}

func TestSourceSizingRefusesOutOfRangeInput(t *testing.T) {
	for _, runs := range []int{-1, 0, 101} {
		if _, err := ResolveSettings(&runtimeconfig.Capacity{ConcurrentRuns: runs}); err == nil {
			t.Fatal("invalid source sizing accepted", runs)
		}
	}
}
