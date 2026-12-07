package cronsync

import (
	"crypto/x509"
	"strings"
	"testing"
)

func TestRefusalScheduleTLSCauseFitsReason(t *testing.T) {
	source := problem(nativeFailure, x509.UnknownAuthorityError{})
	var status Status
	refusalStatus(&status, &refusal{source, nativeFailure})
	if len(source.Reason()) > 40 || status.Error != source.Reason() || !strings.Contains(status.Error, "TLS configuration refused") {
		t.Fatalf("known TLS cause lost from short row: source length=%d source=%q status=%q", len(source.Reason()), source.Reason(), status.Error)
	}
}
