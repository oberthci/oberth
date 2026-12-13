package main

import (
	"fmt"
	"maps"
	"reflect"
	"testing"
)

func TestPublicationKeepsVerifiedSignatureWithoutDigest(t *testing.T) {
	for _, draft := range []bool{false, true} {
		t.Run(fmt.Sprint(draft), func(t *testing.T) {
			p, fake, release := rerunFixture(t, signatureAsset, draft)
			assetNamed(t, release, signatureAsset).Digest = ""
			held := maps.Clone(release.bytes)
			if err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit); err != nil {
				t.Fatal(err)
			}
			var want []string
			if draft {
				want = []string{patchRelease}
			}
			if !reflect.DeepEqual(fake.writes(), want) || !reflect.DeepEqual(held, release.bytes) {
				t.Fatal("verified signature was changed", fake.writes())
			}
		})
	}
}
