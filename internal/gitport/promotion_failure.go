package gitport

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// PromotionFailure carries the request's diagnostic owner into Git work that
// may finish under the cache lifetime. Report must be nonblocking.
type PromotionFailure struct {
	Repository, Source, Stage string
	Report                    func(*UnavailableError)
}

type promotionFailureKey struct{}

func WithPromotionFailure(ctx context.Context, failure PromotionFailure) context.Context {
	return context.WithValue(ctx, promotionFailureKey{}, &failure)
}

func PromotionFailureFrom(ctx context.Context) *PromotionFailure {
	failure, _ := ctx.Value(promotionFailureKey{}).(*PromotionFailure)
	return failure
}

// ClaimLog reports whether the caller writes this failure's one log line.
// Shared Git work hands one error to every caller that joined it: the work's
// starter claims it where the work failed, so a joined caller adds no line.
func (e *UnavailableError) ClaimLog() bool { return e.logged.CompareAndSwap(false, true) }

// Log reports e through the owner unless its one line was already written.
func (p *PromotionFailure) Log(e *UnavailableError) {
	if p != nil && p.Report != nil && e.ClaimLog() {
		p.Report(e)
	}
}

func (e *UnavailableError) Operation(fallback string) string {
	if e.Command != "" {
		return e.Command
	}
	if e.Op == "refresh" {
		return "refresh"
	}
	return fallback
}

// Diagnostic includes only owned context and fixed cause facts. Quoting native
// stderr would escape newlines but retain credentials and URL userinfo.
func (p PromotionFailure) Diagnostic(e *UnavailableError) error {
	side := "server"
	if e.Op == "forge" {
		side = "forge"
	}
	return fmt.Errorf("promote repo=%q source=%q step=%q operation=%q side=%s cache_operation=%q before record: cause=%q", p.Repository, p.Source, p.Stage, e.Operation(p.Stage), side, e.Op, e.NativeFailureCause())
}

// NativeFailureCause never copies free-form native text. Fixed classifications
// retain actionable causes without relying on a credential-pattern blacklist.
func (e *UnavailableError) NativeFailureCause() string {
	err := e.Cause
	if err == nil {
		return "cause unavailable"
	}
	if errors.Is(err, context.Canceled) {
		return "operation cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "operation deadline exceeded"
	}
	cause := e.NativeReason
	if cause != "" {
		cause = strings.TrimSuffix(strings.ToLower(cause), ".")
	} else {
		cause = nativeFailureClass(strings.ToLower(err.Error()))
	}
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) {
		cause += fmt.Sprintf("; exit_status=%d", exit.ExitCode())
	}
	return cause
}

func nativeFailureClass(text string) string {
	for _, class := range []string{
		"non-directory in the way", "cannot lock ref", "no space left on device",
		"permission denied", "host key verification failed", "connection refused",
		"could not resolve hostname", "does not appear to be a git repository",
		"no such file or directory", "the forge evidence was superseded",
	} {
		if strings.Contains(text, class) {
			return class
		}
	}
	return "unclassified native failure"
}
