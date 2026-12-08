package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/releaseverify"
)

func releaseHTTPRefusal(status int, call apiCall) *publicerr.Error {
	code, owner, reason, remedy := publicerr.Forbidden, publicerr.OwnerOperator, "GitHub release request refused", "Repair the configured GitHub endpoint, repository and release permissions before trying again."
	switch {
	case status == 401 || status == 403:
		reason = "GitHub release permission denied"
	case status == 404:
		code, reason = publicerr.NotFound, "GitHub release object not found"
	case status == 409 || status == 422:
		code, owner, reason, remedy = publicerr.InvalidInput, publicerr.OwnerAuthor, "GitHub release request conflicts", "Inspect the release tag and existing assets; correct the requested release before trying again."
	case status == 429 || status >= 500:
		code, owner, reason, remedy = publicerr.Unavailable, publicerr.OwnerInfrastructure, "GitHub release API unavailable", "Inspect the release before retrying publication when the GitHub API recovers."
	}
	e := publicerr.New(code, reason, remedy, storeFailure).WithOwner(owner)
	e.Detail = fmt.Sprintf("GitHub HTTP status: %d\n%s", status, safeReleaseTarget(call))
	return e
}

func invalidReleaseResponse(call apiCall) *publicerr.Error {
	e := publicerr.New(publicerr.SchemaRefused, "GitHub response format invalid", "Verify the configured GitHub API endpoint and supported API version before trying again.", storeFailure)
	e.Detail = safeReleaseTarget(call)
	return e
}

// Only the already-addressed repository endpoint is public, never credentials,
// signed query arguments or arbitrary external URL paths from an HTTP error.
func safeReleaseTarget(call apiCall) string {
	address, err := url.Parse(call.address)
	if err != nil {
		return "GitHub release request"
	}
	if !strings.HasPrefix(address.Path, "/repos/") {
		return "GitHub release request"
	}
	return call.method + " " + address.Hostname() + address.EscapedPath()
}

func releaseFailureOwner(r refusal) (publicerr.Code, publicerr.Owner) {
	switch r {
	case failure:
		return publicerr.Invariant, publicerr.OwnerInvariant
	case registryUnavailable:
		return publicerr.Unavailable, publicerr.OwnerInfrastructure
	case registryResponse:
		return publicerr.SchemaRefused, publicerr.OwnerOperator
	case storeFailure, releaseToken, tokenShared, tokenInside, signingKeyMismatch, keyPinInvalid, imagePrivate, imageMissing, federationConfig, federationExchange, federationImpersonation, federationDirectory:
		return publicerr.Forbidden, publicerr.OwnerOperator
	default:
		return publicerr.InvalidInput, publicerr.OwnerAuthor
	}
}

func releaseDiagnostic(cause error) *publicerr.Error {
	var public *publicerr.Error
	if errors.As(cause, &public) {
		return releasePublicDetail(publicerr.Classify(cause), cause)
	}
	var known refusal
	if errors.As(cause, &known) {
		code, owner := releaseFailureOwner(known)
		var message interface {
			error
			Remedy() string
		}
		errors.As(cause, &message)
		e := publicerr.New(code, message.Error(), message.Remedy(), cause).WithOwner(owner)
		var detail unpublishedImage
		if errors.As(cause, &detail) {
			e.Detail = detail.Detail()
		}
		return e
	}
	var verification releaseverify.Refusal
	if errors.As(cause, &verification) {
		e := publicerr.New(publicerr.Forbidden, verification.Error(), verification.Remedy(), cause)
		return releasePublicDetail(e, cause)
	}
	return releasePublicDetail(publicerr.Dependency("Release operation", cause), cause)
}

func releasePublicDetail(e *publicerr.Error, cause error) *publicerr.Error {
	var file *os.PathError
	if errors.As(cause, &file) {
		e.Detail = fmt.Sprintf("File: %q", file.Path)
	}
	var image unpublishedImage
	if errors.As(cause, &image) {
		e.Detail = image.Detail()
	}
	return e
}

func namedReleaseRefusal(kind refusal, detail string) *publicerr.Error {
	code, owner := releaseFailureOwner(kind)
	e := publicerr.New(code, kind.Error(), kind.Remedy(), kind).WithOwner(owner)
	e.Detail = detail
	return e
}
