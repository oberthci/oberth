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

type nativeFailureClassAnswers struct {
	class   string
	answers []string
}

// nativeFailureClasses map lower-case native Git and forge answers to fixed
// classes, most specific first. In an answer, "*" stands for any text.
func nativeFailureClasses() []nativeFailureClassAnswers {
	return []nativeFailureClassAnswers{
		{"repository archived", []string{"archived so it is read-only", "repo is archived", "repository is archived"}},
		{"protected branch refused", []string{"protected branch", "protected ref", "repository rule violations"}},
		{"write access refused", []string{"permission to * denied", "marked as read only", "not allowed to push", "write access to repository not granted", "permission denied for writing"}},
		{"authentication refused", []string{"permission denied (publickey", "authentication failed", "could not read username", "could not read password", "invalid username or password", "too many authentication failures", "unable to authenticate", "returned error: 401"}},
		{"access refused", []string{"returned error: 403", "access denied"}},
		{"repository not found", []string{"repository not found", "repository '* does not exist", "repository does not exist", "project you were looking for could not be found", "repository you are trying to reach either does not exist"}},
		{"invalid repository name", []string{"not a valid repository name"}},
		{"remote ref missing", []string{"couldn't find remote ref", "could not find remote ref", "remote ref does not exist"}},
		{"remote object missing", []string{"not our ref", "unadvertised object"}},
		{"source ref missing", []string{"src refspec * does not match any"}},
		{"non-fast-forward", []string{"non-fast-forward", "(fetch first)", "updates were rejected because"}},
		{"stale lease", []string{"stale info"}},
		{"ref already exists", []string{"(already exists)"}},
		{"remote hook refused", []string{"hook declined"}},
		{"shallow update refused", []string{"shallow update not allowed"}},
		{"pack too large", []string{"pack exceeds maximum allowed size"}},
		{"pack transfer failed", []string{"index-pack failed", "unpack failed", "did not send all necessary objects", "bad pack header", "rpc failed"}},
		{"object missing", []string{"bad object", "missing object"}},
		{"object store corrupt", []string{"is corrupt", "corrupt loose object", "corrupt packed object"}},
		{"remote refused the update", []string{"[remote rejected]"}},
		{"connection lost", []string{"remote end hung up unexpectedly", "early eof", "unexpected disconnect", "connection reset", "broken pipe", "connection closed by"}},
		{"connection timed out", []string{"connection timed out", "operation timed out"}},
		{"network unreachable", []string{"network is unreachable", "no route to host"}},
		{"forge server error", []string{"returned error: 5", "internal server error", "service unavailable", "bad gateway"}},
		{"non-directory in the way", []string{"non-directory in the way"}},
		{"cannot lock ref", []string{"cannot lock ref"}},
		{"lock file exists", []string{"unable to create *.lock': file exists"}},
		{"no space left on device", []string{"no space left on device"}},
		{"disk quota exceeded", []string{"disk quota exceeded"}},
		{"out of memory", []string{"out of memory", "cannot allocate memory"}},
		{"read-only file system", []string{"read-only file system"}},
		{"permission denied", []string{"permission denied"}},
		{"host key verification failed", []string{"host key verification failed", "remote host identification has changed"}},
		{"connection refused", []string{"connection refused"}},
		{"could not resolve hostname", []string{"could not resolve hostname", "could not resolve host:"}},
		{"does not appear to be a git repository", []string{"does not appear to be a git repository"}},
		{"not a git repository", []string{"not a git repository"}},
		{"no such file or directory", []string{"no such file or directory"}},
		{"the forge evidence was superseded", []string{"the forge evidence was superseded"}},
		{"remote read failed", []string{"could not read from remote repository"}},
	}
}

func nativeFailureClass(text string) string {
	for _, class := range nativeFailureClasses() {
		for _, answer := range class.answers {
			if nativeAnswer(text, answer) {
				return class.class
			}
		}
	}
	return "unclassified native failure"
}

// nativeAnswer reports whether text holds the parts of answer between its
// "*" marks, in order.
func nativeAnswer(text, answer string) bool {
	for part := range strings.SplitSeq(answer, "*") {
		at := strings.Index(text, part)
		if at < 0 {
			return false
		}
		text = text[at+len(part):]
	}
	return true
}
