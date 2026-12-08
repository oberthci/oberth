package installer

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestRefusalInstallerTemporaryKubernetesOwner(t *testing.T) {
	for _, code := range []string{"cluster", "chart", "backup", "upgrade-failed", "upgrade-schema-failed"} {
		for _, cause := range []error{apierrors.NewServiceUnavailable("private"), apierrors.NewTooManyRequests("private", 1), apierrors.NewTimeoutError("private", 1)} {
			for _, source := range []error{cause, chartError("chart", cause)} {
				p := NewProblem(code, source, "")
				e := publicerr.Classify(p)
				if e.Owner() != publicerr.OwnerInfrastructure || !e.Retryable() {
					t.Errorf("temporary API failure: operation=%s code=%s owner=%s retryable=%v reason=%q remedy=%q", code, e.Code(), e.Owner(), e.Retryable(), p.Reason, p.Remedy)
				}
			}
		}
	}
}
