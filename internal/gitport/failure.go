package gitport

import (
	"errors"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (e *UnavailableError) publicFailure() *publicerr.Error {
	if e.DeniedKey != "" {
		p := publicerr.New(publicerr.Forbidden, ForgeDeniedReason, ForgeDeniedRemedy, e.Cause)
		p.Context = []string{"Public key fingerprint: " + e.DeniedKey}
		return p
	}
	var source *publicerr.Error
	if errors.As(e.Cause, &source) {
		return publicerr.Classify(e.Cause)
	}
	if e.Cause != nil {
		return publicerr.Dependency("Git operation", e.Cause)
	}
	reason, remedy := ForgeReason, ForgeRemedy
	if e.Op != "forge" {
		reason, remedy = "The Git operation could not finish.", "Read the repository state before repeating the operation."
	}
	return publicerr.New(publicerr.Unavailable, reason, remedy, nil)
}
