package argojob

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestAccountFailureKeepsTheNamedCauseAndOwner(t *testing.T) {
	accounts := schema.GroupResource{Resource: "serviceaccounts"}
	for _, tc := range []struct {
		cause error
		owner publicerr.Owner
		part  string
	}{
		{apierrors.NewNotFound(accounts, "ci-build"), publicerr.OwnerOperator, `ServiceAccount "ci-build" not found`},
		{apierrors.NewForbidden(accounts, "ci-build", errors.New("secret-SENTINEL")), publicerr.OwnerOperator, "access denied"},
		{errors.New("secret-SENTINEL"), publicerr.OwnerInvariant, "unexpectedly"},
	} {
		p := publicerr.Classify(accountProblem(true, tc.cause))
		if p.Owner() != tc.owner || !strings.Contains(p.Reason()+p.Detail, tc.part) || (p.Owner() == publicerr.OwnerOperator && p.Remedy() != accountRemedy) || p.Retryable() || strings.Contains(p.Error(), "SENTINEL") {
			t.Fatal("account cause was masked", p)
		}
	}
}
