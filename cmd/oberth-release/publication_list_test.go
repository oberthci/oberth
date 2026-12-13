package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// A draft left by an earlier attempt is found wherever GitHub lists it, so a
// rerun never creates a second release for the tag.
func TestPublicationFindsAnOlderDraft(t *testing.T) {
	for _, newer := range []int{9, 10, 25} {
		t.Run(fmt.Sprintf("%d newer releases", newer), func(t *testing.T) {
			p, fake, draft := rerunFixture(t, signatureAsset, true)
			addReleases(fake, newer)
			if err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(fake.writes(), []string{patchRelease}) || draft.Draft || len(fake.releases) != newer+1 {
				t.Fatal("the older draft was not completed", fake.writes())
			}
		})
	}
}

// Only the end of the list shows that a tag has no release. When the bound
// comes first, nothing is created.
func TestPublicationRefusesAnIncompleteReleaseSearch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		releases int
		want     error
	}{
		{"end just inside the bound", 10 * (maxReleasePages - 1), nil},
		{"bound reached", 10 * maxReleasePages, releaseListBound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, fake := githubFixture(t)
			addReleases(fake, tc.releases)
			release, err := p.releaseFor(t.Context(), "v1.0.0")
			if !errors.Is(err, tc.want) {
				t.Fatal("search result differs", err)
			}
			if created := release.ID != 0; created != (tc.want == nil) || created != (len(fake.writes()) == 1) {
				t.Fatal("creation differs", release.ID, fake.writes())
			}
			if err != nil && !strings.Contains(err.Error(), "v1.0.0") {
				t.Fatal("refusal does not name the tag", err)
			}
		})
	}
}

func addReleases(fake *githubFake, count int) {
	for i := range count {
		fake.add(fmt.Sprintf("v0.0.%d", i), i%2 == 0)
	}
}
