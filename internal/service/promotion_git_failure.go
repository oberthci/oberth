package service

import (
	"context"
	"errors"
	"reflect"
	"sync"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

// These Git reads and object writes precede the promotion record and never
// publish a ref. Their native cause belongs in the operator log only.
func (s *Service) promotionContext(ctx context.Context, repo, sha, stage string) context.Context {
	failure := gitport.PromotionFailure{Repository: repo, Source: sha, Stage: stage}
	var once sync.Once
	failure.Report = func(outage *gitport.UnavailableError) {
		once.Do(func() { s.c.OnError(failure.Diagnostic(outage)) })
	}
	return gitport.WithPromotionFailure(ctx, failure)
}

func (s *Service) promotionGitFailure(ctx context.Context, err error, options promotionStart) error {
	var outage *gitport.UnavailableError
	if !errors.As(err, &outage) {
		return err
	}
	facts := gitport.PromotionFailureFrom(ctx)
	next := "Safe to call promote again"
	if options.predecessor != "" && options.successors == 0 {
		next = "Call promote retry for this ID"
	}
	label := "Server"
	remedy := next + "; ask the operator to check the server Git cache if it fails again."
	if outage.Op == "forge" {
		label = "Forge"
		remedy = next + " after the operator restores forge access."
	}
	facts.Report(outage)
	code := publicerr.Unavailable
	failure := " failed"
	if outage.DeniedKey != "" {
		code = publicerr.Forbidden
		failure = " denied the key"
	}
	reason := label + " Git " + outage.Operation(facts.Stage) + failure
	if outage.Command == "" {
		switch {
		case errors.Is(outage.Cause, context.Canceled):
			reason = "Git " + facts.Stage + " cancelled"
			remedy = next + "; the server Git work may still be running."
		case errors.Is(outage.Cause, context.DeadlineExceeded):
			reason = "Git " + facts.Stage + " wait ended"
			remedy = next + "; the server Git work may still be running."
		}
	}
	problem := publicerr.New(code, reason+"; "+promotionFailureRecord(options), remedy, nil)
	problem.Context = []string{"Repository: " + facts.Repository, "Source commit: " + facts.Source, "Step: " + facts.Stage}
	if options.predecessor != "" {
		problem.Context = append(problem.Context, "Existing promotion: "+options.predecessor)
	}
	if outage.DeniedKey != "" {
		problem.Context = append(problem.Context, "Public key fingerprint: "+outage.DeniedKey)
	}
	return reportedPromotionFailure{problem}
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
