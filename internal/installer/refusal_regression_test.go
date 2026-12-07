package installer

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestRefusalInstallerTemporaryKubernetesOwner(t *testing.T) {
	for _, cause := range []error{apierrors.NewServiceUnavailable("private"), apierrors.NewTooManyRequests("private", 1), apierrors.NewTimeoutError("private", 1)} {
		p := NewProblem("cluster", cause, "")
		e := publicerr.Classify(p)
		if e.Owner() != publicerr.OwnerInfrastructure || !e.Retryable() {
			t.Errorf("temporary API failure: code=%s owner=%s retryable=%v reason=%q remedy=%q", e.Code(), e.Owner(), e.Retryable(), p.Reason, p.Remedy)
		}
	}
}
