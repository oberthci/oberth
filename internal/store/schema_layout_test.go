package store

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// Covers: REQ-C7-021
func TestSchemaNumberPinsBaselineLayout(t *testing.T) {
	t.Parallel()
	if baseline29 != baseline28 {
		t.Fatal("schema 29 must preserve the schema 28 layout")
	}
	layouts := map[int]struct{ layout, digest string }{
		22: {baseline22, "1f83cc473e0b10413a8781f74c1d94be42744b3960dda2e598ac22a8c306500f"},
		23: {baseline23, "1f83cc473e0b10413a8781f74c1d94be42744b3960dda2e598ac22a8c306500f"},
		24: {baseline24, "868d49f9421143d33d5a8a3d2e21fabb2cf1d11787f3daf3d8090a901887186f"},
		25: {baseline25, "b49cec2682f80d63acf8e20d7b6a2ad809e39cd4181eb3c39f48ca01eacfc832"},
		26: {baseline26, "be4c6344b59af6566355198810e1bb3d3f1a5564839ed7be9e8f0e76d0cafd33"},
		27: {baseline27, "39c9193ebfccf4d4e992f50fa79d0c8715a37234d34acf1d5139cd23194ea229"},
		28: {baseline28, "4e446e2a6b4be47a546ce5bbba1ff5016d15af4216ffb16042376c9f1d3dd0b9"},
		30: {baseline30, "5e54cfb506a5dd54a285288ec3db50c15e52edb623a638cc93404fc8cf2d7c75"},
		31: {baseline31, "b651e442850273542d5f9256e752c406c4dbcb602d7c345b454938b07890e3ae"},
		32: {baseline32, "3b99eb157fb675d57df9024d8546c9650fcb40bdc70b4cd12ea0573c602acbc1"},
		33: {baseline33, "49a456dd0c735892803be1025f95544c58a7418eac679c89bed6e3eb3293916a"},
		34: {baseline34, "4f68ff2f4d443f489fe8e2021c9f9ce7946b3c8a1329156d9b340f3a0227a243"},
		36: {baseline, "4ffaf2a77d2e2d302842ddd9574d5c6ec1a3c532594794b2d9388894b949a1e8"},
		35: {baseline35, "0843ce434099b77b2a8211ba558962bcf3a616a6dea4f6d0c4692e2aea98ce49"},
	}
	for number, pinned := range layouts {
		got := fmt.Sprintf("%x", sha256.Sum256([]byte(pinned.layout)))
		if got != pinned.digest {
			t.Fatalf("schema %d baseline changed without a schema bump: %s", number, got)
		}
	}
}
