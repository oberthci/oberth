package client

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestClientConfigurationDoesNotBecomeTemporaryOutage(t *testing.T) {
	for _, key := range []string{"authority", "hostname", "expired", "trust", "selected", "profile", "url", "client_cert"} {
		p := failure(key, nil)
		if p.Owner() != publicerr.OwnerOperator || p.Retryable() {
			t.Fatal("client configuration became retryable", key, p)
		}
	}
}

func TestClientRetainsWireOwnerAndRejectsUnknownOwner(t *testing.T) {
	p, ok := resultRefusal([]byte(`{"code":"unavailable","owner":"operator","reason":"Store needs repair","remedy":"Restore store permissions."}`))
	if !ok || p.Owner() != publicerr.OwnerOperator || p.Retryable() {
		t.Fatal("wire owner lost", p, ok)
	}
	if _, ok := resultRefusal([]byte(`{"code":"unavailable","owner":"anything","reason":"Store needs repair","remedy":"Restore store permissions."}`)); ok {
		t.Fatal("unknown owner accepted")
	}
}
