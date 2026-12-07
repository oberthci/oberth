package publicerr

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

func TestKubernetesPreflightDeadlineIsTemporaryWithoutNativeText(t *testing.T) {
	cause := errors.New("client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline")
	e := Kubernetes(fmt.Errorf("private-SENTINEL: %w", cause), nil)
	if e == nil || e.Owner() != OwnerInfrastructure || !e.Retryable() || !errors.Is(e, cause) || strings.Contains(e.Error(), "SENTINEL") {
		t.Fatal("client-go preflight deadline lost its transient diagnosis", e)
	}
	if e := Kubernetes(errors.New("client rate limiter Wait returned an error: private-SENTINEL"), nil); e != nil {
		t.Fatal("opaque limiter error was guessed to be temporary", e)
	}
}

func TestKubernetesRefusalKeepsOnlyVisibleObjectOrPolicy(t *testing.T) {
	for _, tc := range []struct {
		cause   error
		visible bool
		want    string
		owner   Owner
	}{
		{apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "build-key"), true, `Secret "build-key" not found`, OwnerOperator},
		{apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "private-SENTINEL"), false, `Secret not found`, OwnerOperator},
		{apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "hidden-token"), false, `Secret not found`, OwnerOperator},
		{apierrors.NewInvalid(schema.GroupKind{Kind: "Workflow"}, "build", field.ErrorList{field.Invalid(field.NewPath("spec", "entrypoint"), "secret-SENTINEL", "private-SENTINEL")}), true, `Workflow "build" invalid`, OwnerAuthor},
		{apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "build", errors.New(`violates PodSecurity "baseline:latest": secret-SENTINEL`)), true, `PodSecurity "baseline:latest" refused`, OwnerAuthor},
		{apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, "build", errors.New(`User "private-SENTINEL" cannot create resource "workflows"`)), true, `Workflow "build" access denied`, OwnerOperator},
	} {
		e := Kubernetes(tc.cause, func(string, string) bool { return tc.visible })
		if e == nil || e.Reason() != tc.want || e.Owner() != tc.owner || e.Retryable() {
			t.Fatal("wrong native refusal", e)
		}
		body, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "SENTINEL") || strings.Contains(string(body), "hidden-token") || !errors.Is(e, tc.cause) {
			t.Fatal("native refusal leaked or lost cause", string(body))
		}
	}
}
