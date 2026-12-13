package gitssh

import (
	"context"
	"errors"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/crypto/ssh"
)

// submissionFailure is evidence from the installed transport, never inferred
// from Git's exit status or arbitrary stderr. Underlying forge classes survive.
type submissionFailure struct {
	cause     error
	submitted bool
}

func (e *submissionFailure) Error() string { return e.cause.Error() }
func (e *submissionFailure) Unwrap() error { return e.cause }

func pushBoundary(command string, submitted bool, err error) error {
	var boundary *submissionFailure
	var remote *ssh.ExitError
	if err == nil || !strings.HasPrefix(command, "git-receive-pack") || errors.As(err, &remote) || errors.As(err, &boundary) {
		return err
	}
	return &submissionFailure{cause: err, submitted: submitted}
}

const PushLocalReason = "Local transport failed"
const PushLocalRefusal = "Push could not start its connection."
const PushLocalRemedy = "Fix the reported local SSH command or key path, then run the push again."
const PushUnknownReason = "Push outcome unknown"
const PushUnknownRefusal = "Push result is unknown; the connection ended before its reply."
const PushUnknownRemedy = "Run git ls-remote oberth; compare the pushed refs before pushing again."

// PushDiagnostic scopes caller wording to the client shim. Cache forge readers
// continue to classify Run's underlying transport and refusal reasons.
func PushDiagnostic(err error) error {
	var boundary *submissionFailure
	if !errors.As(err, &boundary) {
		return err
	}
	if !boundary.submitted && (RefusalFailure(err.Error()) || TransportFailure(err.Error()) || strings.Contains(err.Error(), ReasonEnded) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return err
	}
	refusal, remedy := PushLocalRefusal, PushLocalRemedy
	if boundary.submitted {
		refusal, remedy = PushUnknownRefusal, PushUnknownRemedy
	}
	// This replaces the transport wording at the client boundary. Keeping its
	// public error as a child would merge two remedies during classification.
	// Forge readers still receive Run's original error tree.
	var cause error
	if errors.Is(err, context.Canceled) {
		cause = context.Canceled
	}
	return publicerr.New(publicerr.Unavailable, refusal, remedy, cause)
}
