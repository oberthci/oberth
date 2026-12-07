package publicerr

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"io/fs"
	"net"
	"syscall"
)

// Dependency classifies an opaque external failure without disclosing its text.
// A transport or OS error is evidence; an arbitrary string is not an outage.
func Dependency(subject string, cause error) *Error {
	var public *Error
	if errors.As(cause, &public) {
		return Classify(cause)
	}
	reason, remedy := systemFailure(cause)
	code := Forbidden
	if reason == "" {
		code, reason, remedy = Invariant, "failed unexpectedly", "Report this Oberth failure with the operation and server diagnostics."
		if Temporary(cause) {
			code, reason, remedy = Unavailable, "is unavailable", "Read the operation's state before retrying when the service recovers."
		}
	}
	reason, detail := dependencyReason(subject, reason)
	e := New(code, reason, remedy, cause)
	e.Detail = detail
	if code == Forbidden {
		e = e.WithOwner(OwnerOperator)
		e.ID = "dependency-configuration"
	}
	return e
}

// dependencyReason keeps the complete cause in the row; long operation context stays in Detail.
func dependencyReason(subject, diagnosis string) (string, string) {
	full := subject + " " + diagnosis
	if len(full) > 40 {
		return "Dependency " + diagnosis, full
	}
	return full, ""
}

// Temporary recognizes actual transport interruption, never arbitrary error text.
func Temporary(cause error) bool {
	if reason, _ := systemFailure(cause); reason != "" {
		return false
	}
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, io.EOF) || errors.Is(cause, io.ErrUnexpectedEOF) {
		return true
	}
	for _, interrupted := range []error{syscall.ECONNRESET, syscall.ECONNREFUSED, syscall.EPIPE, syscall.ETIMEDOUT, syscall.EHOSTUNREACH, syscall.ENETUNREACH} {
		if errors.Is(cause, interrupted) {
			return true
		}
	}
	var network net.Error
	if errors.As(cause, &network) && network.Timeout() {
		return true
	}
	var operation *net.OpError
	return errors.As(cause, &operation)
}

func systemFailure(cause error) (string, string) {
	var trust x509.UnknownAuthorityError
	var validity x509.CertificateInvalidError
	var hostname x509.HostnameError
	var dns *net.DNSError
	if RemoteTLSRefusal(cause) || errors.As(cause, &trust) || errors.As(cause, &validity) || errors.As(cause, &hostname) {
		return "TLS configuration refused", "Ask the operator to repair the configured endpoint, certificate or trust roots."
	}
	if errors.As(cause, &dns) && dns.IsNotFound {
		return "endpoint not found", "Ask the operator to correct the configured hostname or restore its DNS record."
	}
	switch {
	case errors.Is(cause, fs.ErrPermission), errors.Is(cause, syscall.EROFS):
		return "access denied", "Ask the operator to restore access to the configured path or volume."
	case errors.Is(cause, syscall.ENOSPC), errors.Is(cause, syscall.EDQUOT):
		return "storage is full", "Ask the operator to free disk space or quota before trying again."
	case errors.Is(cause, fs.ErrNotExist):
		return "path not found", "Ask the operator to restore the configured path before trying again."
	}
	return "", ""
}

// RemoteTLSRefusal recognizes a peer's finite credential alerts without
// treating every connection failure as invalid client credentials.
func RemoteTLSRefusal(cause error) bool {
	var operation *net.OpError
	if !errors.As(cause, &operation) || operation.Op != "remote error" || operation.Err == nil {
		return false
	}
	switch operation.Err.Error() {
	case "tls: bad certificate", "tls: expired certificate", "tls: certificate expired", "tls: unknown certificate authority", "tls: certificate required", "tls: access denied", "tls: unknown certificate":
		return true
	}
	return false
}
