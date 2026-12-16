package store

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// Covers: REQ-C7-021
func TestSchemaNumberPinsBaselineLayout(t *testing.T) {
	t.Parallel()
	for number, definition := range map[int]string{22: baseline22, 23: baseline23} {
		got := fmt.Sprintf("%x", sha256.Sum256([]byte(definition)))
		if got != "1f83cc473e0b10413a8781f74c1d94be42744b3960dda2e598ac22a8c306500f" {
			t.Fatalf("schema %d baseline changed without a schema bump: %s", number, got)
		}
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline24))); got != "868d49f9421143d33d5a8a3d2e21fabb2cf1d11787f3daf3d8090a901887186f" {
		t.Fatalf("schema 24 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline))); got != "c421571ff4f2058c6b6355735f356320bc9c6f0bd75b7aadafdc58df94b341f9" {
		t.Fatalf("schema 25 baseline changed without a schema bump: %s", got)
	}
}
