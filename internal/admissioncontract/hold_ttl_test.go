package admissioncontract

import (
	"math"
	"testing"
	"time"
)

func TestHoldTTLBounds(t *testing.T) {
	limit := int64(MaxHoldTTL / time.Second)
	for _, seconds := range []int64{math.MinInt64, -1, 0, 1, limit, limit + 1, math.MaxInt64} {
		if got, want := ValidHoldTTL(seconds), seconds == 1 || seconds == limit; got != want {
			t.Errorf("ValidHoldTTL(%d) = %t, want %t", seconds, got, want)
		}
	}
}
