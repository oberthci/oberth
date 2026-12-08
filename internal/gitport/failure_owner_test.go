package gitport

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestForgeRefusalKeepsItsOwnerAndNeverRendersNativeText(t *testing.T) {
	for _, tc := range []struct {
		failure error
		code    publicerr.Code
		owner   publicerr.Owner
	}{
		{&UnavailableError{Op: "forge", DeniedKey: "SHA256:own-key", Cause: errors.New("secret-SENTINEL")}, publicerr.Forbidden, publicerr.OwnerOperator},
		{&UnavailableError{Op: "forge", Cause: errors.New("secret-SENTINEL")}, publicerr.Unavailable, publicerr.OwnerInfrastructure},
		{&UnavailableError{Op: "read", Cause: publicerr.New(publicerr.Forbidden, "Git host pin was refused", "Correct this forge's host pin.", errors.New("secret-SENTINEL"))}, publicerr.Forbidden, publicerr.OwnerOperator},
		{&UnavailableError{Op: "git", Cause: errors.New("secret-SENTINEL")}, publicerr.Invariant, publicerr.OwnerInvariant},
		{&UnavailableError{Op: "read", Cause: context.DeadlineExceeded}, publicerr.Invariant, publicerr.OwnerInvariant},
	} {
		e := publicerr.Classify(tc.failure)
		body, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if e.Code() != tc.code || e.Owner() != tc.owner || strings.Contains(string(body)+e.Error(), "SENTINEL") {
			t.Fatal("forge failure owner lost or native text disclosed", string(body))
		}
	}
}
