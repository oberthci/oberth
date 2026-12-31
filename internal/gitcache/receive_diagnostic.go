package gitcache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"

	"github.com/oberthci/oberth/internal/gitport"
)

type receiveDiagnostic struct {
	cause error
	text  string
}

func (e *receiveDiagnostic) Error() string       { return e.text }
func (e *receiveDiagnostic) GitFeedback() string { return e.text }
func (e *receiveDiagnostic) Unwrap() error       { return e.cause }

// The reservation owner is generated locally before Git starts. Only that ID
// and fixed descriptions can cross SSH, even when Git prints a path or URL.
func (c *Cache) explainReceive(result receiveCompletion, err error) error {
	if err == nil {
		return nil
	}
	var reported interface{ Reported() bool }
	var feedback interface{ GitFeedback() string }
	var failure *gitport.UnavailableError
	if errors.As(err, &reported) && reported.Reported() || errors.As(err, &feedback) {
		return err
	}
	if !errors.As(err, &failure) || failure.Op == "forge" || failure.DeniedKey != "" {
		return err
	}
	phase := "Git receive"
	if result.err == nil {
		phase = "Push delivery"
	}
	reason := phase + " " + receiveCause(err) + "."
	if c.config.Log != nil {
		c.config.Log("Git receive failed", result.owner+" "+reason)
	}
	check := "Check the remote ref and runs"
	if result.accepted {
		check = "Check the accepted refs and runs"
	}
	return &receiveDiagnostic{cause: err, text: reason + " " + check + " before retrying. Give the operator " + result.owner}
}

func receiveCause(err error) string {
	var exit *exec.ExitError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "was cancelled"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "reply incomplete"
	case errors.Is(err, io.ErrShortWrite):
		return "reply write failed"
	case errors.As(err, &exit):
		if exit.ExitCode() < 0 {
			return "stopped by a signal"
		}
		return fmt.Sprintf("exited with code %d", exit.ExitCode())
	}
	return "failed"
}
