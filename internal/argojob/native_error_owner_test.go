package argojob

import (
	"encoding/json"
	"errors"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNativeDependencyOwnersAndPrivateDetails(t *testing.T) {
	for _, tc := range []struct {
		cause  error
		owner  publicerr.Owner
		reason string
	}{
		{apierrors.NewBadRequest("secret-SENTINEL"), publicerr.OwnerAuthor, "invalid"},
		{apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, "private-SENTINEL", errors.New("secret-SENTINEL")), publicerr.OwnerOperator, "access denied"},
		{apierrors.NewServiceUnavailable("secret-SENTINEL"), publicerr.OwnerInfrastructure, "temporarily unavailable"},
		{errors.New("unexpected-secret-SENTINEL"), publicerr.OwnerInvariant, "unexpectedly"},
		{syscall.EACCES, publicerr.OwnerOperator, "access denied"},
	} {
		e := publicerr.Classify(nativeFailure(tc.cause))
		if e.Owner() != tc.owner || !strings.Contains(e.Reason(), tc.reason) {
			t.Fatal("wrong native owner/reason", e)
		}
		body, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "SENTINEL") || e.Retryable() != (tc.owner == publicerr.OwnerInfrastructure) {
			t.Fatal("native failure leaked or retained unsafe retry", string(body))
		}
	}
}
