package argojob_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestMissingEffectiveServiceAccountIsNamedAtAdmission(t *testing.T) {
	e := newTestExecutor(t, argojob.Config{Accounts: fake.Accounts{Names: map[string]string{}}})
	_, err := e.Hooks(nativebinding.Preparation{}).VerifyIdentities(t.Context(), admissioncontract.IdentityRequest{Mode: admissioncontract.ModeSubmit, Namespace: "ci", PipelineAccount: "missing-pipeline"})
	var public *publicerr.Error
	if !errors.As(err, &public) || !apierrors.IsNotFound(err) || !strings.Contains(public.Detail, "ServiceAccount missing-pipeline missing") {
		t.Fatal("missing effective account was unnamed", err)
	}
}
