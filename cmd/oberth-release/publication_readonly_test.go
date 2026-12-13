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

func TestPublicationRefusesAnUnverifiableFinishedDraftAsset(t *testing.T) {
	p, fake, release := rerunFixture(t, "", true)
	index := slices.IndexFunc(release.Assets, func(a githubAsset) bool { return a.Name == "artifact" })
	release.Assets[index].Digest = ""
	release.bytes["artifact"] = []byte("completed bytes from an earlier build")
	release.Assets[index].Size = int64(len(release.bytes["artifact"]))
	err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit)
	if !errors.Is(err, assetUnconfirmed) || len(fake.writes()) != 0 {
		t.Fatalf("unverifiable finished file: err=%v writes=%v", err, fake.writes())
	}
}

func TestPublicationReplacesUnverifiableDraftSignature(t *testing.T) {
	p, fake, release := rerunFixture(t, signatureAsset, true)
	index := slices.IndexFunc(release.Assets, func(a githubAsset) bool { return a.Name == signatureAsset })
	release.Assets[index].Digest = ""
	err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit)
	if err != nil || release.Draft || string(release.bytes[signatureAsset]) != "again "+signatureAsset {
		t.Fatalf("draft signature not replaced: err=%v writes=%v", err, fake.writes())
	}
}
