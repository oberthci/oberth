package sourcedelivery

import (
	"context"
	"errors"
	"testing"

	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestReleasedAuthReadFailuresUseExistingProtocol(t *testing.T) {
	for _, operation := range []string{"review", "pod"} {
		t.Run(operation, func(t *testing.T) {
			calls := 0
			k := KubernetesAuth{
				Review: func(context.Context, *auth.TokenReview) (*auth.TokenReview, error) {
					if operation == "review" {
						calls++
						return nil, apierrors.NewServiceUnavailable("private-SENTINEL")
					}
					return &auth.TokenReview{Status: auth.TokenReviewStatus{Authenticated: true, User: auth.UserInfo{Username: "system:serviceaccount:runs:executor", Extra: map[string]auth.ExtraValue{"authentication.kubernetes.io/pod-name": {"pod"}, "authentication.kubernetes.io/pod-uid": {"uid"}}}}}, nil
				},
				Pod: func(context.Context, string, string) (*core.Pod, error) {
					calls++
					return nil, apierrors.NewServiceUnavailable("private-SENTINEL")
				},
			}
			_, err := k.Authenticate(t.Context(), "bound")
			var failure *Failure
			if calls != 1 || !errors.As(err, &failure) || failure.Code != "unavailable" || failure.Reason != "other" {
				t.Fatalf("released auth protocol changed: calls=%d err=%v", calls, err)
			}
		})
	}
}
