package sourcedelivery

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"net/http"
)

// A bound Pod sees a finite failure class, never the server's broader authority
// or a native diagnostic naming another repository, secret or grant.
func (s *Server) classifiedFailure(w http.ResponseWriter, cause error) {
	diagnosed := sourceFailure(cause)
	switch diagnosed.Owner() {
	case publicerr.OwnerAuthor:
		s.fail(w, 400, "invalid_request", "")
	case publicerr.OwnerOperator:
		s.fail(w, 403, "forbidden", "")
	case publicerr.OwnerInfrastructure:
		s.fail(w, 503, "unavailable", "other")
	default:
		s.fail(w, 500, "internal", "")
	}
}

func sourceFailure(cause error) *publicerr.Error {
	if diagnosed := publicerr.Kubernetes(cause, nil); diagnosed != nil {
		return diagnosed
	}
	return publicerr.Dependency("Source delivery", cause)
}

func (e *Failure) Unwrap() error {
	code, owner := publicerr.Invariant, publicerr.OwnerInvariant
	switch e.Code {
	case "invalid_request", "too_large":
		code, owner = publicerr.InvalidInput, publicerr.OwnerAuthor
	case "gone":
		code, owner = publicerr.NotFound, publicerr.OwnerAuthor
	case "forbidden", "unauthenticated":
		code, owner = publicerr.Forbidden, publicerr.OwnerOperator
	case "not_configured":
		code, owner = publicerr.Unavailable, publicerr.OwnerOperator
	case "unavailable":
		code, owner = publicerr.Unavailable, publicerr.OwnerInfrastructure
	}
	return publicerr.New(code, e.Error(), e.Remedy(), nil).WithOwner(owner)
}
