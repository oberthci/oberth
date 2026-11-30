package gitcache

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
)

func TestEvidenceValidationDoesNotAllocate(t *testing.T) {
	now := time.Unix(2000000000, 0)
	r := Remote{repository: "origin/team/producer", URL: "ssh://git@forge.oberth.ci/team/producer.git", RepositoryID: 123, DefaultBranch: "refs/heads/main", producerLookup: true}
	p := "/cache/origin/team/producer.git"
	c := &Cache{ctx: t.Context(), answers: newHeadAnswers(), config: Config{Now: func() time.Time { return now }}}
	c.answers.mu.Lock()
	s := c.evidenceState(t.Context(), p, r)
	c.answers.mu.Unlock()
	proof := s.token(p)
	proof.at = now
	result := outcome{head: gitport.Ref{Name: r.DefaultBranch, ObjectSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", CommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, proof: proof}
	s.answer, c.answers.stores[p] = result, s
	allocations := testing.AllocsPerRun(1000, func() {
		if !c.validEvidence(context.Background(), r, result) {
			t.Fatal("current producer proof was refused")
		}
	})
	if allocations != 0 {
		t.Fatal("producer proof validation allocated", allocations)
	}
	for _, field := range []string{"URL", "RepositoryID", "DefaultBranch"} {
		changed := r
		switch field {
		case "URL":
			changed.URL += "-different"
		case "RepositoryID":
			changed.RepositoryID++
		case "DefaultBranch":
			changed.DefaultBranch = "refs/heads/other"
		}
		if c.validEvidence(t.Context(), changed, result) {
			t.Fatal("proof crossed a different forge identity", field)
		}
	}
}

func TestRegistrationScopesUseCanonicalPrefixes(t *testing.T) {
	for _, tc := range []struct {
		repo string
		want [4]string
	}{
		{"origin/team/producer", [4]string{"", "origin", "origin/team", "origin/team/producer"}},
		{"origin/team", [4]string{"", "origin", "origin/team", "origin/team"}},
		{"origin", [4]string{"", "origin", "origin/", "origin"}},
		{"", [4]string{"", "", "/", ""}},
	} {
		if got := registrationScopes(tc.repo); got != tc.want {
			t.Fatal("registration scope changed", tc.repo, got, tc.want)
		}
	}
}
