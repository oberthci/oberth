package argojob

import (
	"context"
	"errors"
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
	return publicerr.New(publicerr.Unavailable, unavailableReason, nativeRemedy, cause)
}
func nativeFailure(cause error) error {
	if cause == nil {
		return publicerr.New(publicerr.Unavailable, unavailableReason, nativeRemedy, nil)
	}
	if diagnosed := publicerr.Kubernetes(cause, nil); diagnosed != nil {
		return diagnosed
	}
	return publicerr.Dependency("Native execution", cause)
}
func accountMissing(ci bool, cause error) error {
	reason := accountReason
	if ci {
		reason = ciAccountReason
	}
	return publicerr.New(publicerr.Forbidden, reason, accountRemedy, cause).WithOwner(publicerr.OwnerOperator)
}

// Account reads concern the admitted account, so its returned name is visible.
// Only an observed temporary failure permits pushing the same commit again.
func accountProblem(ci bool, cause error) error {
	var uid *accountUIDError
	if errors.As(cause, &uid) {
		p := publicerr.Classify(accountMissing(ci, cause))
		if publicerr.NativeName(uid.name) {
			_, p.Detail = publicerr.ObjectReason("ServiceAccount", uid.name, "has no matching UID")
		}
		return p
	}
	if apiBusy(cause) {
		return publicerr.New(publicerr.Unavailable, busyReason, busyRemedy, cause)
	}
	if diagnosed := publicerr.Kubernetes(cause, func(kind, _ string) bool { return kind == "ServiceAccount" }); diagnosed != nil {
		if diagnosed.Owner() == publicerr.OwnerOperator {
			p := publicerr.New(diagnosed.Code(), diagnosed.Reason(), accountRemedy, cause).WithOwner(diagnosed.Owner())
			p.Detail = diagnosed.Detail
			return p
		}
		return diagnosed
	}
	return publicerr.Dependency("Step account read", cause)
}

func apiBusy(err error) bool {
	if diagnosed := publicerr.Kubernetes(err, nil); diagnosed != nil {
		return diagnosed.Retryable()
	}
	return publicerr.Temporary(err)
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
		return withDetail(publicerr.New(publicerr.Unavailable, "Hold status access denied", "Ask the operator to restore pods/exec access in the run namespace, then list holds again.", cause))
	}
	return unavailable(cause)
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
		case holdRelease:
			remedy = p.Remedy()
		case holdSiblingWait:
			remedy = holdWaitingRemedy
		case holdGone:
			remedy = holdRemedy
		case holdRetry:
			remedy = model.HoldRetryRemedy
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
	p := publicerr.Classify(err)
	if p.Reason() == "secret step after rerun" {
		return "secret step follows"
	}
	return strings.TrimSuffix(p.Reason(), "; push for a full run")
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
	return &holdRecoveryError{resumeRefusal(reason, detail), holdRetry}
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
