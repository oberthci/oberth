package publicerr

import (
	"crypto/x509"
	"errors"
	"net"
	"testing"
)

func TestDependencyConfigurationIsNotATransientTransportFailure(t *testing.T) {
	for _, cause := range []error{
		x509.UnknownAuthorityError{},
		&net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")},
		&net.OpError{Op: "dial", Err: &net.DNSError{Name: "private-SENTINEL", IsNotFound: true}},
	} {
		p := Dependency("Configured service", cause)
		if p.Owner() != OwnerOperator || p.Retryable() {
			t.Fatal("permanent configuration became retryable", p)
		}
	}
}
