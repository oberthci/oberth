package service

import (
	"context"
	"errors"
	"reflect"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

// These Git reads and object writes precede the promotion record and never
// publish a ref. Their native cause belongs in the operator log only.
func (s *Service) promotionContext(ctx context.Context, repo, sha, stage string) context.Context {
	failure := gitport.PromotionFailure{Repository: repo, Source: sha, Stage: stage}
	failure.Report = func(outage *gitport.UnavailableError) { s.c.OnError(failure.Diagnostic(outage)) }
	return gitport.WithPromotionFailure(ctx, failure)
}

func (s *Service) promotionGitFailure(ctx context.Context, err error, options promotionStart) error {
	outage := promotionOutage(err)
	if outage == nil {
		return err
	}
	facts := gitport.PromotionFailureFrom(ctx)
	facts.Log(outage)
	code := publicerr.Unavailable
	if outage.DeniedKey != "" {
		code = publicerr.Forbidden
	}
	reason, remedy := promotionFailureAnswer(outage, facts.Stage, options)
	problem := publicerr.New(code, reason+"; "+promotionFailureRecord(options), remedy, nil)
	problem.Context = []string{"Repository: " + facts.Repository}
	if validID(facts.Source) {
		// The policy read precedes the SHA check; an unchecked SHA is left out.
		problem.Context = append(problem.Context, "Source commit: "+facts.Source)
	}
	problem.Context = append(problem.Context, "Step: "+facts.Stage)
	if options.predecessor != "" {
		problem.Context = append(problem.Context, "Existing promotion: "+options.predecessor)
	}
	if outage.DeniedKey != "" {
		problem.Context = append(problem.Context, "Public key fingerprint: "+outage.DeniedKey)
	}
	return reportedPromotionFailure{problem}
}

// promotionOutage is the Git failure err reports, or nil for an answer that
// stands as it is. A repository lock or gate wait ends with the bare context
// error; a public answer, such as a fetch still running, keeps its own words.
func promotionOutage(err error) *gitport.UnavailableError {
	var outage *gitport.UnavailableError
	if errors.As(err, &outage) {
		return outage
	}
	var public *publicerr.Error
	if errors.As(err, &public) || !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return &gitport.UnavailableError{Op: "wait", Cause: err}
}

func promotionFailureAnswer(outage *gitport.UnavailableError, stage string, options promotionStart) (reason, remedy string) {
	next := "Safe to call promote again"
	if options.predecessor != "" && options.successors == 0 {
		next = "Call promote retry for this ID"
	}
	if outage.Command == "" && (errors.Is(outage.Cause, context.Canceled) || errors.Is(outage.Cause, context.DeadlineExceeded)) {
		reason = "Git " + stage + " wait ended"
		if errors.Is(outage.Cause, context.Canceled) {
			reason = "Git " + stage + " cancelled"
		}
		// Only forge work that this caller stopped waiting for runs on; a
		// lock wait or a stopping cache leaves no Git work behind.
		if outage.Op == "forge" {
			return reason, next + "; the server Git work may still be running."
		}
		return reason, next + "."
	}
	label, remedy := "Server", next+"; ask the operator to check the server Git cache if it fails again."
	if outage.Op == "forge" {
		label, remedy = "Forge", next+" after the operator restores forge access."
	}
	failure := " failed"
	if outage.DeniedKey != "" {
		failure = " denied the key"
	}
	return label + " Git " + outage.Operation(stage) + failure, remedy
}

func promotionFailureRecord(options promotionStart) string {
	if options.predecessor == "" {
		return "no promotion recorded."
	}
	if options.successors > 0 {
		return "promotion failed."
	}
	return "promotion unchanged."
}

type reportedPromotionFailure struct{ problem *publicerr.Error }

func (e reportedPromotionFailure) Error() string { return e.problem.Error() }
func (e reportedPromotionFailure) Unwrap() error { return e.problem }

// Preserve independent state/cleanup faults joined to a reported refusal.
func unreportedPromotionFailure(err error) error {
	var reported reportedPromotionFailure
	if !errors.As(err, &reported) {
		return err
	}
	// Match this node only; matching a descendant could hide a joined fault.
	if reflect.TypeOf(err) == reflect.TypeFor[reportedPromotionFailure]() {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var remaining []error
		for _, child := range joined.Unwrap() {
			remaining = append(remaining, unreportedPromotionFailure(child))
		}
		return errors.Join(remaining...)
	}
	return unreportedPromotionFailure(errors.Unwrap(err))
}

func (s *Service) reportMovingFailure(err error) {
	if remaining := unreportedPromotionFailure(err); remaining != nil {
		s.c.OnError(remaining)
	}
}
