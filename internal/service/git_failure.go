package service

import (
	"errors"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

func gitUnavailable(outage *gitport.UnavailableError, cause error) *publicerr.Error {
	return publicerr.New(publicerr.Unavailable, outage.Reason(), outage.Remedy(), cause)
}

func namedPublicationFailure(cause error) *publicerr.Error {
	var public *publicerr.Error
	if errors.As(cause, &public) {
		return publicerr.Classify(cause)
	}
	var outage *gitport.UnavailableError
	if errors.As(cause, &outage) {
		return gitUnavailable(outage, cause)
	}
	return nil
}
