package argojob

import (
	"errors"
	"net"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// A nonnil refusal is positive rejection or non-dispatch evidence. A lost
// connection, timeout, or synthesized proxy status leaves the outcome unknown.
func createRefusal(cause error) error {
	reason, code := createRejection(cause)
	if reason == "" {
		return nil
	}
	err := publicerr.New(code, reason, "Correct the reported cluster problem, then rerun the run.", cause)
	err.Detail = cause.Error()
	return err
}

func createRejection(cause error) (string, publicerr.Code) {
	code := publicerr.InvalidInput
	var op *net.OpError
	if errors.As(cause, &op) && op.Op == "dial" {
		return "Workflow API connection failed", code
	}
	if apierrors.IsUnexpectedServerError(cause) {
		return "", code
	}
	if apierrors.IsForbidden(cause) || apierrors.IsUnauthorized(cause) {
		return createDenied(cause)
	}
	if apierrors.IsInternalError(cause) {
		var status apierrors.APIStatus
		if errors.As(cause, &status) && strings.Contains(status.Status().Message, "failed calling webhook ") {
			return "Workflow webhook unavailable", code
		}
		return "", code
	}
	for _, answer := range []struct {
		rejected bool
		reason   string
	}{
		{apierrors.IsInvalid(cause), "Workflow spec invalid"},
		{apierrors.IsBadRequest(cause), "Workflow request invalid"},
		{apierrors.IsNotFound(cause), "Workflow namespace missing"},
		{apierrors.IsMethodNotSupported(cause), "Workflow API method unsupported"},
		{apierrors.IsRequestEntityTooLargeError(cause), "Workflow request too large"},
		{apierrors.IsNotAcceptable(cause), "Workflow request format unsupported"},
		{apierrors.IsUnsupportedMediaType(cause), "Workflow request format unsupported"},
		{apierrors.IsTooManyRequests(cause), "Workflow API throttled"},
		{apierrors.IsServiceUnavailable(cause), "Workflow API unavailable"},
		{apierrors.IsConflict(cause), "Workflow create conflicted"},
	} {
		if answer.rejected {
			return answer.reason, code
		}
	}
	return "", code
}

func createDenied(cause error) (string, publicerr.Code) {
	code := publicerr.InvalidInput
	if authorizationRefusal(cause) {
		code = publicerr.Forbidden
	}
	var status apierrors.APIStatus
	if errors.As(cause, &status) && strings.Contains(status.Status().Message, "exceeded quota:") {
		return "Workflow quota exceeded", code
	}
	return "Workflow create forbidden", code
}

func createUnknown(cause error) error {
	return publicerr.New(publicerr.Unavailable, "Workflow create outcome unknown", "Inspect this run's fixed Workflow; restart to recover its identity before starting another run.", cause)
}
