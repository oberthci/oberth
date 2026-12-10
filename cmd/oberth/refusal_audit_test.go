package main

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestInstallationMappingKeepsKnownCauseAndRecovery(t *testing.T) {
	cause := publicerr.New(publicerr.Unavailable, "Secret store is sealed.", "An administrator runs oberth unseal, then retry.", errors.New("private-SENTINEL"))
	for _, code := range []string{"cluster", "chart", "upgrade-failed", "backup"} {
		err := installer.NewProblem(code, cause, "")
		var got *publicerr.Error
		if !errors.As(installationFailure(err), &got) {
			t.Fatal("installation lost public refusal", code)
		}
		if got.Code() != publicerr.Unavailable || !strings.Contains(got.Reason()+got.Detail+strings.Join(got.Context, "\n"), cause.Reason()) || !strings.Contains(got.Remedy()+got.Detail+strings.Join(got.Context, "\n"), cause.Remedy()) {
			t.Fatalf("%s hid cause or owner: %v", code, got)
		}
		if strings.Contains(got.Error(), "private-SENTINEL") || !strings.Contains(got.Remedy()+strings.Join(got.Context, "\n"), err.Remedy) {
			t.Fatalf("%s lost operation recovery or exposed private cause: %v", code, got)
		}
	}
}

func TestInstallationPartialDetailKeepsCauseRemedy(t *testing.T) {
	cause := publicerr.New(publicerr.Unavailable, "Secret store is sealed.", "An administrator runs oberth unseal, then retry.", errors.New("private-SENTINEL"))
	problem := installer.NewProblem("upgrade-failed", cause, cause.Reason())
	got := errorRefusal(installationFailure(problem))
	if !strings.Contains(got.Remedy+strings.Join(got.Context, "\n"), cause.Remedy()) {
		t.Fatal("partial cause detail hid its required operator action", got)
	}
}

func TestSecretBrokerRefusalCarriesExplicitOutcome(t *testing.T) {
	for _, tc := range []struct {
		err     error
		outcome string
		status  int
	}{
		{&sourcedelivery.Failure{Code: "unavailable", Reason: "auth-cap"}, "capacity", 503},
		{publicerr.New(publicerr.Unavailable, "Secret store is sealed.", "Unseal the store.", nil), "sealed", 503},
		{publicerr.New(publicerr.Unavailable, "Secret store connection failed.", "Restore store access.", nil), "unavailable", 502},
		{&sourcedelivery.Failure{Code: "forbidden"}, "denied", 403},
	} {
		w := httptest.NewRecorder()
		secretDeliveryRefusal(w, tc.err)
		if w.Code != tc.status || w.Header().Get("X-Oberth-Secret-Outcome") != tc.outcome || w.Body.Len() != 0 {
			t.Fatalf("broker lost outcome: %d %v", w.Code, w.Header())
		}
		if tc.outcome != "capacity" && w.Header().Get("Retry-After") != "" {
			t.Fatal("deterministic failure received transport retry hint")
		}
		if tc.outcome == "capacity" && w.Header().Get("Retry-After") != "1" {
			t.Fatal("capacity lost backpressure")
		}
	}
}

func TestCommandFallbackDoesNotInventAConnectionCause(t *testing.T) {
	got := errorRefusal(errors.New("private-SENTINEL"))
	if got.Reason != "Command failed." || got.Remedy != "Inspect the command diagnostics; report this failure if its cause is unknown." || got.Detail != "" {
		t.Fatal("unknown command failure invented a cause", got)
	}
}

func TestGenericCLIFactoriesKeepPublicCause(t *testing.T) {
	cause := publicerr.New(publicerr.Forbidden, "SSH identity refused.", "Ask the operator to authorize this key.", errors.New("private-SENTINEL"))
	for _, err := range []error{serverError("stopped", cause), serverError("cache", cause), serverError("logs", cause), serverError("retention", cause)} {
		got := errorRefusal(err)
		if got.Reason != cause.Reason() || got.Remedy != cause.Remedy() || publicerr.Classify(err).Code() != cause.Code() || strings.Contains(got.Reason+got.Detail+strings.Join(got.Context, "\n"), "SENTINEL") {
			t.Fatalf("generic factory lost public owner/cause: %+v", got)
		}
	}
}

func TestBrokerIdentityDenialRequiresOperatorRepair(t *testing.T) {
	for _, cause := range []error{
		apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, "private-SENTINEL", errors.New("private-SENTINEL")),
		apierrors.NewUnauthorized("private-SENTINEL"),
		apierrors.NewBadRequest("private-SENTINEL"),
	} {
		err := brokerIdentityFailure(cause)
		w := httptest.NewRecorder()
		secretDeliveryRefusal(w, err)
		if w.Code != 502 || w.Header().Get("X-Oberth-Secret-Outcome") != "identity" || w.Header().Get("Retry-After") != "" || w.Body.Len() != 0 || !errors.Is(err, cause) || strings.Contains(err.Error(), "SENTINEL") {
			t.Fatal("identity denial became retryable or exposed private data", w.Code, w.Header(), err)
		}
	}
	safe := publicerr.New(publicerr.Forbidden, "Workflow ownership differs.", "Inspect the named Workflow.", apierrors.NewUnauthorized("private-SENTINEL"))
	if got := publicerr.Classify(brokerIdentityFailure(safe)); got.Reason() != safe.Reason() || got.Code() != safe.Code() {
		t.Fatal("a public identity refusal was reclassified", got)
	}
}
