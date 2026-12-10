package argojob

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNativeCatchAllNamesKnownFailureWithoutPrivateValues(t *testing.T) {
	for _, tc := range []struct {
		cause  error
		reason string
	}{
		{apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "private-SENTINEL", errors.New("private-SENTINEL")), "Native API access denied"},
		{apierrors.NewUnauthorized("private-SENTINEL"), "Native API access denied"},
		{apierrors.NewBadRequest("private-SENTINEL"), "Native API rejected the request"},
		{apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "private-SENTINEL"), "Native object is missing"},
	} {
		got := publicerr.Classify(unavailable(tc.cause))
		if got.Reason() != tc.reason || strings.Contains(got.Error(), "SENTINEL") || !errors.Is(got, tc.cause) {
			t.Fatalf("known native cause hidden or private data exposed: %v", got)
		}
	}
	cause := publicerr.New(publicerr.Forbidden, "Workflow ownership differs", bindingRemedy, nil)
	if got := publicerr.Classify(unavailable(cause)); got.Reason() != cause.Reason() || got.Code() != cause.Code() {
		t.Fatal("public native cause was replaced", got)
	}
}

func TestAccountDenialIsNotReportedAsMissingAccount(t *testing.T) {
	for _, cause := range []error{apierrors.NewForbidden(schema.GroupResource{Resource: "serviceaccounts"}, "private-SENTINEL", errors.New("private-SENTINEL")), apierrors.NewUnauthorized("private-SENTINEL")} {
		p := publicerr.Classify(accountProblem(true, cause))
		if p.Reason() != "Step account access denied" || !strings.Contains(p.Remedy(), "operator") || strings.Contains(p.Error(), "SENTINEL") {
			t.Fatal("account denial hidden as absence", p)
		}
	}
}
