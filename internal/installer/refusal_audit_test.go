package installer

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestInstallerGenericClusterRefusalRetainsSafeCause(t *testing.T) {
	for _, tc := range []struct {
		cause  error
		reason string
		code   publicerr.Code
	}{
		{apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "private-SENTINEL", errors.New("private-SENTINEL")), "Cluster API access denied.", publicerr.Forbidden},
		{apierrors.NewUnauthorized("private-SENTINEL"), "Cluster API access denied.", publicerr.Forbidden},
		{apierrors.NewBadRequest("private-SENTINEL"), "Cluster API rejected the request.", publicerr.InvalidInput},
		{apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "private-SENTINEL"), "Required cluster object is missing.", publicerr.NotFound},
	} {
		for _, code := range []string{"cluster", "chart"} {
			p := NewProblem(code, tc.cause, "reviewed operation: "+tc.cause.Error())
			var known *publicerr.Error
			if !errors.As(p, &known) || known.Code() != tc.code || known.Reason() != tc.reason || !errors.Is(p, tc.cause) {
				t.Fatalf("%s hides a known cause: %v", code, p)
			}
			if !strings.Contains(p.Detail, "reviewed operation:") || strings.Contains(p.Error(), "SENTINEL") || !strings.Contains(upgradeCause(p), tc.reason) || !strings.Contains(upgradeCause(p), known.Remedy()) {
				t.Fatalf("nested installation lost safe cause or exposed private data: %v / %s", p, upgradeCause(p))
			}
		}
	}
}
