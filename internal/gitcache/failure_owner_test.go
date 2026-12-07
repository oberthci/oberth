package gitcache

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestForgeRefusalPreservesPolicyDiagnosis(t *testing.T) {
	cause := publicerr.New(publicerr.Forbidden, `Forge key "build" refused`, "Repair this repository's forge key.", nil)
	p := publicerr.Classify(forgeRefusal(reasonForgeFailed, remedyForgeFailed, "origin/team/repo", cause))
	if p.Reason() != cause.Reason() || p.Owner() != publicerr.OwnerOperator || p.Retryable() {
		t.Fatal("forge wrapper masked policy", p)
	}
}

func TestPublicationPolicyCarriesVisibleRefAndOperatorOwner(t *testing.T) {
	r := model.Publication{Repo: "origin/team/repo", Ref: "refs/heads/build"}
	p := publicerr.Classify(publicationPolicyRefusal(r))
	if p.Reason() != `Ref "refs/heads/build" refused` || p.Owner() != publicerr.OwnerOperator || p.Retryable() || !strings.Contains(p.Detail, r.Ref) || !strings.Contains(p.Detail, r.Repo) {
		t.Fatal("publication lost visible ref or policy owner", p)
	}
}
