package main

import (
	"errors"
	"slices"
	"testing"
)

func TestPublicationRefusesToFillAPublicRelease(t *testing.T) {
	for _, name := range []string{"artifact", "SHA256SUMS", signatureAsset} {
		t.Run(name, func(t *testing.T) {
			p, fake, release := rerunFixture(t, signatureAsset, false)
			release.Assets = slices.DeleteFunc(release.Assets, func(a githubAsset) bool { return a.Name == name })
			delete(release.bytes, name)
			err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit)
			if !errors.Is(err, immutable) || len(fake.writes()) != 0 {
				t.Fatalf("incomplete public release: err=%v writes=%v", err, fake.writes())
			}
		})
	}
}
