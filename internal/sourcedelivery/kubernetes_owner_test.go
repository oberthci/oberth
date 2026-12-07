package sourcedelivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestKubernetesTokenReviewDoesNotTurnEveryFailureIntoCapacity(t *testing.T) {
	for _, tc := range []struct {
		cause error
		owner publicerr.Owner
	}{
		{apierrors.NewBadRequest("secret-SENTINEL"), publicerr.OwnerOperator},
		{apierrors.NewForbidden(schema.GroupResource{Resource: "tokenreviews"}, "hidden-token", errors.New("secret-SENTINEL")), publicerr.OwnerOperator},
		{apierrors.NewServiceUnavailable("secret-SENTINEL"), publicerr.OwnerInfrastructure},
		{errors.New("client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline"), publicerr.OwnerInfrastructure},
		{errors.New("secret-SENTINEL"), publicerr.OwnerInvariant},
	} {
		k := KubernetesAuth{Review: func(context.Context, *auth.TokenReview) (*auth.TokenReview, error) { return nil, tc.cause }, Pod: func(context.Context, string, string) (*core.Pod, error) { return nil, nil }}
		_, err := k.Authenticate(t.Context(), "bound-token")
		p := publicerr.Classify(err)
		if p.Owner() != tc.owner || strings.Contains(p.Error(), "SENTINEL") || strings.Contains(p.Error(), "hidden-token") {
			t.Fatal("TokenReview failure lost owner or private names", p)
		}
	}
}
