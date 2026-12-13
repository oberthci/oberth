package restartretry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"syscall"
	"testing"
)

func TestRefusedDialRequiresEveryLeafAndInitialDial(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	for _, err := range []error{refused, fmt.Errorf("wrapped: %w", refused), &net.OpError{Op: "dial", Err: errors.Join(syscall.ECONNREFUSED, syscall.ECONNREFUSED)}} {
		if !RefusedDial(err) {
			t.Fatal("refusal lost", err)
		}
	}
	for _, err := range []error{nil, syscall.ECONNREFUSED, &net.OpError{Op: "read", Err: syscall.ECONNREFUSED}, &net.OpError{Op: "dial", Err: syscall.EACCES}, &net.OpError{Op: "dial", Err: errors.Join(syscall.ECONNREFUSED, syscall.EACCES)}, errors.Join(refused, context.Canceled), errors.Join(refused, &net.OpError{Op: "read", Err: syscall.ECONNREFUSED}), errors.Join(refused, syscall.ECONNREFUSED)} {
		if RefusedDial(err) {
			t.Fatal("permanent, sent, or mixed failure retried", err)
		}
	}
}

func TestRefusedDialDoesNotBorrowOperationAcrossJoinedBranches(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	cause := &url.Error{Op: "Post", URL: "https://fixture.invalid", Err: errors.Join(refused, syscall.ECONNREFUSED)}
	if RefusedDial(cause) {
		t.Fatal("HTTP wrapper supplied a sibling's dial operation to an unclassified error")
	}
}
