package argojob

import (
	"crypto/tls"
	"errors"
	"net"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// A nonnil refusal is positive rejection or non-dispatch evidence. A lost
// connection, timeout, or synthesized proxy status leaves the outcome unknown.
func createRefusal(cause error) *publicerr.Error {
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
	if reason := createNonDispatch(cause); reason != "" {
		return reason, code
	}
	if apierrors.IsUnexpectedServerError(cause) {
		return "", code
	}
	if apierrors.IsForbidden(cause) || apierrors.IsUnauthorized(cause) {
		return createDenied(cause)
	}
	if apierrors.IsInternalError(cause) {
		var status apierrors.APIStatus
		if errors.As(cause, &status) && createWebhookRejected(status.Status().Message) {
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

func createWebhookRejected(message string) bool {
	return strings.Contains(message, "failed calling webhook ") || strings.TrimPrefix(message, "Internal error occurred: ") == "webhook has no endpoints"
}

func createNonDispatch(cause error) string {
	var certificate *tls.CertificateVerificationError
	if errors.As(cause, &certificate) {
		return "Workflow API TLS verification failed"
	}
	var op *net.OpError
	if errors.As(cause, &op) && op.Op == "dial" {
		return "Workflow API connection failed"
	}
	return ""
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

// The original POST diagnostic stays distinct from a subsequent lookup error.
func createUnknown(cause error) *publicerr.Error {
	e := publicerr.New(publicerr.Unavailable, "Workflow create outcome unknown", "Inspect this run's fixed Workflow; restart to recover its identity before starting another run.", cause)
	if cause != nil {
		e.Detail = cause.Error()
	}
	return e
}

func savedCreateResult(result model.WorkflowCreateResult) *publicerr.Error {
	if !result.Refused {
		e := createUnknown(nil)
		e.Detail = result.Detail
		return e
	}
	code := publicerr.InvalidInput
	if result.Forbidden {
		code = publicerr.Forbidden
	}
	e := publicerr.New(code, result.Reason, "Correct the reported cluster problem, then rerun the run.", nil)
	e.Detail = result.Detail
	return e
}
