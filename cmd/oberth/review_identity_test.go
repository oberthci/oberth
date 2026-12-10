package main

import (
	"crypto/x509"
	"fmt"
	"github.com/oberthci/oberth/internal/secretstore"
	"net/http/httptest"
	"testing"
)

func TestReviewBrokerTrustFailureDoesNotClaimCapacity(t *testing.T) {
	cause := fmt.Errorf("workflow read: %w", x509.UnknownAuthorityError{Cert: &x509.Certificate{}})
	w := httptest.NewRecorder()
	secretDeliveryRefusal(w, brokerIdentityFailure(cause))
	if w.Header().Get("Retry-After") != "" || w.Header().Get(secretstore.BrokerOutcomeHeader) == "capacity" {
		t.Fatalf("deterministic cluster trust failure advertised as capacity: status=%d outcome=%q retry=%q", w.Code, w.Header().Get(secretstore.BrokerOutcomeHeader), w.Header().Get("Retry-After"))
	}
}
