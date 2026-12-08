package gitport

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNamedGitFailuresKeepReleasedGuidance(t *testing.T) {
	for _, tc := range []struct {
		name           string
		err            *UnavailableError
		code           publicerr.Code
		reason, remedy string
	}{
		{"forge", &UnavailableError{Op: "forge", Cause: errors.New("private native output")}, publicerr.Unavailable, ForgeReason, ForgeRemedy},
		{"denied key", &UnavailableError{Op: "forge", DeniedKey: "SHA256:own-key", Cause: errors.New("private native output")}, publicerr.Forbidden, ForgeDeniedReason, ForgeDeniedRemedy},
		{"named cause", &UnavailableError{Op: "read", Cause: publicerr.New(publicerr.Forbidden, "Git host pin refused", "Correct the host pin.", nil)}, publicerr.Forbidden, "Git host pin refused", "Correct the host pin."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := publicerr.Classify(tc.err)
			if p.Code() != tc.code || p.Reason() != tc.reason || p.Remedy() != tc.remedy {
				t.Fatalf("got %s %q %q; want %s %q %q", p.Code(), p.Reason(), p.Remedy(), tc.code, tc.reason, tc.remedy)
			}
		})
	}
}

func TestNamedGitBoundaryKeepsReleasedCause(t *testing.T) {
	cause := &UnavailableError{Op: "fetch", Cause: errors.New("private native output")}
	const reason, remedy = "upstream could not be read", "Restore the upstream registration."
	p := publicerr.Classify(publicerr.New(publicerr.Unavailable, reason, remedy, cause))
	if p.Code() != publicerr.Unavailable || p.Reason() != reason || p.Remedy() != remedy {
		t.Fatalf("named boundary lost: %s %q %q", p.Code(), p.Reason(), p.Remedy())
	}
}
