package argojob

import (
	"context"
	"errors"
	"strings"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

const commitResumeRemedy = "Ask an administrator to check the server's commit resume refused log for this run and step."

type commitStageError struct {
	stage string
	err   error
}

func (e *commitStageError) Error() string { return e.err.Error() }
func (e *commitStageError) Unwrap() error { return e.err }

func commitStage(stage string, err error) error {
	var staged *commitStageError
	if err == nil || errors.As(err, &staged) {
		return err
	}
	return &commitStageError{stage: stage, err: err}
}

func (e *Executor) commitResumeRefusal(ctx context.Context, q HoldResumeRequest, err error) error {
	if err == nil {
		return nil
	}
	stage := "preflight"
	var staged *commitStageError
	if errors.As(err, &staged) {
		stage = staged.stage
	}
	e.config.Logger.WarnContext(ctx, "commit resume refused", "run", q.Binding.RunID, "step", q.Hold.Step, "stage", stage, "cause", commitFailureCause(err))
	p := publicerr.Classify(err)
	if p.Reason() == assistpatch.UnavailableReason {
		out := publicerr.New(p.Code(), p.Reason(), commitResumeRemedy, commitSourceCause{err})
		out.ID, out.Detail, out.Context = p.ID, p.Detail, p.Context
		return out
	}
	return err
}

// Public errors deliberately hide their causes; server diagnostics need the
// underlying failure, bounded to one readable line.
func commitFailureCause(err error) string {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var causes []string
		for _, child := range joined.Unwrap() {
			causes = append(causes, commitFailureCause(child))
		}
		return commitCauseLine(strings.Join(causes, "; "))
	}
	if cause := errors.Unwrap(err); cause != nil {
		return commitFailureCause(cause)
	}
	return commitCauseLine(err.Error())
}

func commitCauseLine(cause string) string {
	line := []rune(strings.Join(strings.Fields(cause), " "))
	return string(line[:min(len(line), 160)])
}

// Retain error identity without adding the source-delivery remedy back when
// public classification walks this commit-route failure.
type commitSourceCause struct{ err error }

func (e commitSourceCause) Error() string        { return commitFailureCause(e.err) }
func (e commitSourceCause) Is(target error) bool { return errors.Is(e.err, target) }
