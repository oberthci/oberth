package argojob

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// API and client backpressure carry positive transient evidence; unknown
// errors, absent accounts and access denials require diagnosis or repair.
func TestAccountProblemCallsTheAPIBusyOnlyForTransientAnswers(t *testing.T) {
	t.Parallel()
	accounts := schema.GroupResource{Resource: "serviceaccounts"}
	for _, tc := range []struct {
		name  string
		cause error
		busy  bool
	}{
		{"no API answer", errors.New("client rate limiter Wait returned an error"), false},
		{"deadline", context.DeadlineExceeded, true},
		{"rate limiter", errors.New("rate: Wait(n=1) would exceed context deadline"), true},
		{"too many requests", apierrors.NewTooManyRequests("slow down", 1), true},
		{"internal error", apierrors.NewInternalError(errors.New("etcd")), true},
		{"service unavailable", apierrors.NewServiceUnavailable("restarting"), true},
		{"gateway timeout", apierrors.NewTimeoutError("took too long", 1), true},
		{"not found", apierrors.NewNotFound(accounts, "ci"), false},
		{"forbidden", apierrors.NewForbidden(accounts, "ci", errors.New("no create")), false},
		{"unauthorized", apierrors.NewUnauthorized("token expired"), false},
		{"denied by a webhook", apierrors.NewBadRequest("denied"), false},
		{"invalid", apierrors.NewInvalid(schema.GroupKind{Kind: "ServiceAccount"}, "ci", nil), false},
		{"method not allowed", apierrors.NewMethodNotSupported(accounts, "create"), false},
		{"no UID", &accountUIDError{name: "ci"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := accountProblem(true, fmt.Errorf("account ci: %w", tc.cause))
			var public *publicerr.Error
			if !errors.As(err, &public) {
				t.Fatal("no public refusal", err)
			}
			if busy := public.Remedy() == busyRemedy; busy != tc.busy {
				t.Fatalf("busy %v, want %v: %s %s", busy, tc.busy, public.Reason(), public.Remedy())
			}
			if !tc.busy {
				want := "operator"
				if tc.name == "not found" {
					want = "Install the admitted step account"
				}
				if !strings.Contains(public.Remedy(), want) {
					t.Fatal("a permanent or unknown answer lost its repair remedy", public.Remedy())
				}
			}
		})
	}
}
