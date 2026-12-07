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
		failure *UnavailableError
		owner   publicerr.Owner
	}{
		{&UnavailableError{Op: "forge", DeniedKey: "SHA256:own-key", Cause: errors.New("secret-SENTINEL")}, publicerr.OwnerOperator},
		{&UnavailableError{Op: "forge", Cause: publicerr.New(publicerr.Forbidden, "Git host pin was refused", "Correct this forge's host pin.", errors.New("secret-SENTINEL"))}, publicerr.OwnerOperator},
		{&UnavailableError{Op: "read", Cause: context.DeadlineExceeded}, publicerr.OwnerInfrastructure},
		{&UnavailableError{Op: "git", Cause: errors.New("secret-SENTINEL")}, publicerr.OwnerInvariant},
	} {
		e := publicerr.Classify(tc.failure)
		body, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if e.Owner() != tc.owner || strings.Contains(string(body)+tc.failure.Error(), "SENTINEL") {
			t.Fatal("forge failure owner lost or native text disclosed", string(body))
		}
	}
}
