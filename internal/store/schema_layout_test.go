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
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline30))); got != "5e54cfb506a5dd54a285288ec3db50c15e52edb623a638cc93404fc8cf2d7c75" {
		t.Fatalf("schema 30 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline31))); got != "b651e442850273542d5f9256e752c406c4dbcb602d7c345b454938b07890e3ae" {
		t.Fatalf("schema 31 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline32))); got != "3b99eb157fb675d57df9024d8546c9650fcb40bdc70b4cd12ea0573c602acbc1" {
		t.Fatalf("schema 32 baseline changed without a schema bump: %s", got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline))); got != "49a456dd0c735892803be1025f95544c58a7418eac679c89bed6e3eb3293916a" {
		t.Fatalf("schema 33 baseline changed without a schema bump: %s", got)
	}
}
