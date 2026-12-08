package secretstore

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestStoreConnectionKeepsReleasedGuidance(t *testing.T) {
	for _, cause := range []error{errors.New("private diagnostic"), fs.ErrPermission, context.DeadlineExceeded} {
		p := publicerr.Classify(refuse("connect", cause))
		if p.Code() != publicerr.Unavailable || p.Reason() != "Secret store connection failed." || p.Remedy() != "Check the store address, certificate and readiness, then retry." || !errors.Is(p, cause) {
			t.Fatalf("named store connection lost: %s %q %q", p.Code(), p.Reason(), p.Remedy())
		}
	}
}
