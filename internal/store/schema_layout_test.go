package store

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// Covers: REQ-C7-021
func TestSchemaNumberPinsBaselineLayout(t *testing.T) {
	t.Parallel()
	for number, definition := range map[int]string{22: baseline22, 23: baseline} {
		got := fmt.Sprintf("%x", sha256.Sum256([]byte(definition)))
		if got != "1f83cc473e0b10413a8781f74c1d94be42744b3960dda2e598ac22a8c306500f" {
			t.Fatalf("schema %d baseline changed without a schema bump: %s", number, got)
		}
	}
}
