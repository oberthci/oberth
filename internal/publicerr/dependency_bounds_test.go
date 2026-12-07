package publicerr

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
)

func TestDependencyReasonsFitEveryCallerAndKeepCause(t *testing.T) {
	subjects := []string{"GitHub release API", "GitHub release response", "Database", "Source delivery", "Git identity lookup", "Git receive", "Server connection", "Git operation", "Authentication", "Workflow creation", "Schedule dependency", "Native execution", "Step account read", "Installation", "Secret store", "Run log storage", "Secret presence", "Release operation", "Publication", strings.Repeat("Long operation ", 10)}
	for _, subject := range subjects {
		for _, row := range []struct {
			cause error
			fact  string
		}{
			{x509.UnknownAuthorityError{}, "TLS configuration refused"},
			{&net.DNSError{IsNotFound: true}, "endpoint not found"},
			{syscall.EACCES, "access denied"}, {syscall.EROFS, "access denied"},
			{syscall.ENOSPC, "storage is full"}, {syscall.EDQUOT, "storage is full"},
			{syscall.ENOENT, "path not found"},
			{context.DeadlineExceeded, "unavailable"},
			{errors.New("private-SENTINEL"), "failed unexpectedly"},
		} {
			t.Run(subject+"/"+row.fact, func(t *testing.T) {
				p := Dependency(subject, row.cause)
				if len(p.Reason()) > 40 || !strings.Contains(p.Reason(), row.fact) || p.Remedy() == "" || len(p.Remedy()) > 120 || strings.Contains(p.Error(), "SENTINEL") {
					t.Fatalf("subject=%q: reason=%q remedy=%q", subject, p.Reason(), p.Remedy())
				}
				if !strings.Contains(p.Reason(), subject) && !strings.Contains(p.Detail, subject) {
					t.Fatal("operation context lost", p)
				}
			})
		}
	}
}
