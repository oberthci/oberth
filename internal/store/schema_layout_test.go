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
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline25))); got != "b49cec2682f80d63acf8e20d7b6a2ad809e39cd4181eb3c39f48ca01eacfc832" {
		t.Fatalf("schema 25 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline26))); got != "be4c6344b59af6566355198810e1bb3d3f1a5564839ed7be9e8f0e76d0cafd33" {
		t.Fatalf("schema 26 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline27))); got != "39c9193ebfccf4d4e992f50fa79d0c8715a37234d34acf1d5139cd23194ea229" {
		t.Fatalf("schema 27 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline28))); got != "4e446e2a6b4be47a546ce5bbba1ff5016d15af4216ffb16042376c9f1d3dd0b9" {
		t.Fatalf("schema 28 baseline changed without a schema bump: %s", got)
	}
	if baseline29 != baseline28 {
		t.Fatal("schema 29 must preserve the schema 28 layout")
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline30))); got != "131ac11850a2feac0e255e29be3c58ed2b74b4920c8fcf9043f823b908e9464d" {
		t.Fatalf("schema 30 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline))); got != "4bb0482c8b972cc758a90bf9366746cae3290fa848b1a43eedfcc984674fe3a2" {
		t.Fatalf("schema 31 baseline changed without a schema bump: %s", got)
	}
}
