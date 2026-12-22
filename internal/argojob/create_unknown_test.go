package argojob_test

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRepeatedCreateAfterUnknownNeverRepostsOrReportsSuccess(t *testing.T) {
	p, e, native := fixture(t)
	native.CreateError = errors.New("create reply lost")
	for range 2 {
		b, err := e.Create(t.Context(), p)
		if err == nil || publicerr.Permanent(err) || publicerr.Classify(err).Detail != "create reply lost" || b.Workflow.UID != "" {
			t.Fatal("missing read erased create uncertainty", b, err)
		}
	}
	if native.Posts != 1 || native.Gets != 2 {
		t.Fatal("repeated create dispatched again", native.Posts, native.Gets)
	}
}
