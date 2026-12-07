package secretstore

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestOwnedBrokerSealedOutcomeKeepsItsProtocol(t *testing.T) {
	// Capacity 503 is consumed separately using Retry-After=1. The owned
	// broker's remaining 503 is its sealed-store outcome, independent of body.
	response := &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(`{"private":"secret-SENTINEL"}`))}
	_, err := decodeResponse(response, nil, Request{Method: "POST", Path: brokerPath})
	p := publicerr.Classify(err)
	if p.Reason() != "Secret store is sealed." || p.Owner() != publicerr.OwnerOperator || p.Retryable() || strings.Contains(p.Error(), "SENTINEL") {
		t.Fatal("owned broker protocol changed or exposed its body", p)
	}
}
