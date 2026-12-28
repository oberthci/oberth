package argojob

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

const (
	helperImageReason = "Installation image is not digest-pinned"
	helperImageRemedy = "Ask the operator to install or upgrade Oberth with a digest-pinned release."
	execStartReason   = "Command could not start in the held step"
	execStartRemedy   = "Check the command exists in the step image and try again."
	execTimeoutReason = "Command timed out"
	execTimeoutRemedy = "Use a shorter command or a larger timeout_s, at most 900."
	absentReason      = "Workflow is absent"
	bindingReason     = "Workflow ownership differs"
	accountReason     = "Step account is missing"
	ciAccountReason   = "CI account for the step is missing"
	busyReason        = "Admission ran out of time"
	busyRemedy        = "The cluster API was busy; push the same commit again."
	holdReason        = "Hold is no longer available"
	limitReason       = "Hold operation exceeds its limit"
	unavailableReason = "Native execution is unavailable"
	bindingRemedy     = "Inspect the persisted run and its named Workflow."
	accountRemedy     = "Install the admitted step account and retry the push."
	holdRemedy        = model.HoldGoneRemedy
	limitRemedy       = "Use at most 15 minutes and 4 MiB for an inspection command."
	nativeRemedy      = "Read the run status before retrying the operation."
)

// ErrAbsent is returned only for a native NotFound, never an API outage.
func absent(cause error) error {
	return publicerr.New(publicerr.NotFound, absentReason, bindingRemedy, errors.Join(ErrAbsent{}, cause))
}

type ErrAbsent struct{}

func (ErrAbsent) Error() string { return absentReason }
func ownership(cause error) error {
	return publicerr.New(publicerr.Forbidden, bindingReason, bindingRemedy, errors.Join(&nativebinding.Refusal{}, cause))
}
func unavailable(cause error) error {
	var public *publicerr.Error
	if errors.As(cause, &public) {
		return cause
	}
	reason, remedy := unavailableReason, nativeRemedy
	switch {
	case apierrors.IsForbidden(cause), apierrors.IsUnauthorized(cause):
		reason = "Native API access denied"
		remedy = "Ask the operator to restore native API access in the run namespace before repeating the operation."
	case apierrors.IsInvalid(cause), apierrors.IsBadRequest(cause):
		reason = "Native API rejected the request"
		remedy = "Ask the operator to inspect the native request and cluster policy before repeating the operation."
	case apierrors.IsNotFound(cause):
		reason = "Native object is missing"
		remedy = "Inspect the run and its Workflow; restore the required native object before repeating the operation."
	}
	return publicerr.New(publicerr.Unavailable, reason, remedy, cause)
}
func accountMissing(ci bool, cause error) error {
	reason := accountReason
	if ci {
		reason = ciAccountReason
	}
	return withDetail(publicerr.New(publicerr.Unavailable, reason, accountRemedy, cause))
}

// Only known API or client backpressure offers pushing again. A missing
// account needs installation; other refusals need an operator diagnosis.
func accountProblem(ci bool, cause error) error {
	if apierrors.IsForbidden(cause) || apierrors.IsUnauthorized(cause) {
		return publicerr.New(publicerr.Unavailable, "Step account access denied", "Ask the operator to restore ServiceAccount read/create access in the run namespace before submitting again.", cause)
	}
	var uid *accountUIDError
	if errors.As(cause, &uid) {
		return withDetail(publicerr.New(publicerr.Unavailable, "Step account identity is invalid", "Ask the operator to repair the admitted ServiceAccount name and UID before submitting again.", cause))
	}
	if apierrors.IsNotFound(cause) {
		return accountMissing(ci, cause)
	}
	if apiBusy(cause) {
		return publicerr.New(publicerr.Unavailable, busyReason, busyRemedy, cause)
	}
	return publicerr.New(publicerr.Unavailable, "Step account check failed", "Ask the operator to inspect the ServiceAccount API and client configuration before submitting again.", cause)
}

func apiBusy(err error) bool {
	var transport net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &transport) && transport.Timeout() {
		return true
	}
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
			err = next
		}
		return err != nil && strings.HasPrefix(err.Error(), "rate: Wait(") && strings.HasSuffix(err.Error(), "would exceed context deadline")
	}
	switch status.Status().Code {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

type accountUIDError struct{ name string }

func (e *accountUIDError) Error() string { return "account " + e.name + " has no matching UID" }

func withDetail(e *publicerr.Error) *publicerr.Error {
	if cause := errors.Unwrap(e); cause != nil {
		e.Detail = cause.Error()
	}
	return e
}
func notHeld(cause error) error {
	return changedHold(holdReason, cause)
}

func changedHold(reason string, cause error) error {
	return &holdRecoveryError{publicerr.New(publicerr.Conflict, reason, holdRemedy, cause), holdGone}
}

func holdStatusError(cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	if apierrors.IsForbidden(cause) || apierrors.IsUnauthorized(cause) {
		return publicerr.New(publicerr.Unavailable, "Hold status access denied", "Ask the operator to restore pods/exec access in the run namespace, then list holds again.", cause)
	}
	return unavailable(cause)
}
func holdDeadlineProblem(template string) error {
	problem := publicerr.New(publicerr.InvalidInput, "Invalid activeDeadlineSeconds for hold", "Use positive whole seconds with room for the hold window, or disable assistance for this push.", nil)
	problem.Context = []string{"Template " + template}
	return problem
}

func limited() error { return publicerr.New(publicerr.InvalidInput, limitReason, limitRemedy, nil) }

const (
	childNotRecorded      = "scheduled child not recorded"
	childAdmissionInvalid = "scheduled admission annotation is invalid"
	childAdmissionPending = "scheduled admission not found"
	childObserved         = "scheduled run observed"
	childRemedy           = "Check that the Workflow was created by its Oberth schedule."
)

func childError(code publicerr.Code, reason string, cause error) error {
	return publicerr.New(code, reason, childRemedy, cause)
}

// Keep held actions on the hold path even when a shared native check refuses.
func holdActionError(err error) error {
	if !holdRefusal(err) {
		return err
	}
	p := publicerr.Classify(err)
	remedy := model.HoldAbandonRemedy
	var recovery *holdRecoveryError
	if errors.As(err, &recovery) {
		switch recovery.recovery {
		case holdRelease, holdRetry:
			remedy = p.Remedy()
		case holdSiblingWait:
			remedy = holdWaitingRemedy
		case holdGone:
			remedy = holdRemedy
		}
	}
	e := publicerr.New(p.Code(), strings.TrimSuffix(p.Reason(), "; push for a full run"), remedy, nil)
	e.ID, e.Detail, e.Context = p.ID, p.Detail, p.Context
	return e
}

func holdRefusal(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	switch publicerr.Classify(err).Code() {
	case publicerr.Conflict, publicerr.InvalidTransition, publicerr.Forbidden, publicerr.NotFound:
		return true
	}
	return false
}

func holdListingReason(err error) string {
	return strings.TrimSuffix(publicerr.Classify(err).Reason(), "; push for a full run")
}

const holdWaitingDetail = "waiting: another step is still running"
const holdWaitingRemedy = "Inspect the held step now; retry resume after the other step finishes."

// Recovery follows the check that refused, independently of public wording.
type holdRecovery uint8

const (
	holdRetry holdRecovery = iota + 1
	holdRelease
	holdGone
	holdSiblingWait
)

type holdRecoveryError struct {
	error
	recovery holdRecovery
}

func (e *holdRecoveryError) Unwrap() error { return e.error }

func retryHoldRefusal(reason, detail string) error {
	e := publicerr.New(publicerr.InvalidTransition, reason, model.HoldRetryRemedy, nil)
	e.Detail = detail
	return &holdRecoveryError{e, holdRetry}
}

func siblingWait(waiting bool) error {
	if !waiting {
		return nil
	}
	p := publicerr.New(publicerr.InvalidTransition, holdWaitingDetail, holdWaitingRemedy, nil)
	p.Detail = holdWaitingDetail
	return &holdRecoveryError{p, holdSiblingWait}
}

func holdWaiting(err error) bool {
	var recovery *holdRecoveryError
	return errors.As(err, &recovery) && recovery.recovery == holdSiblingWait
}
