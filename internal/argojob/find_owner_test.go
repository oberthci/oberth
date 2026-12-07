package argojob_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestFindUsesNativeOwnerWithoutChangingHoldMapper(t *testing.T) {
	for _, tc := range []struct {
		cause error
		owner publicerr.Owner
	}{
		{apierrors.NewBadRequest("private-SENTINEL"), publicerr.OwnerAuthor},
		{apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, "hidden-token", errors.New("private-SENTINEL")), publicerr.OwnerOperator},
		{apierrors.NewServiceUnavailable("private-SENTINEL"), publicerr.OwnerInfrastructure},
		{errors.New("private-SENTINEL"), publicerr.OwnerInvariant},
	} {
		p, e, f := fixture(t)
		f.GetError = tc.cause
		r := stateport.Run{}
		r.ID = p.View().RunID
		_, found, err := e.Find(t.Context(), r)
		diagnosed := publicerr.Classify(err)
		if found || !errors.Is(err, tc.cause) || diagnosed.Owner() != tc.owner || diagnosed.Retryable() != (tc.owner == publicerr.OwnerInfrastructure) || strings.Contains(diagnosed.Error(), "SENTINEL") || strings.Contains(diagnosed.Error(), "hidden-token") {
			t.Fatal("Find lost native ownership, privacy or cause", diagnosed)
		}
	}
}
