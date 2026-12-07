package secretstore

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestStore503NeedsSealedEvidenceAndKeepsOwner(t *testing.T) {
	for _, tc := range []struct {
		body   string
		owner  publicerr.Owner
		sealed bool
	}{
		{`{"errors":["Vault is sealed"]}`, publicerr.OwnerOperator, true},
		{`{"private":"secret-SENTINEL"}`, publicerr.OwnerInfrastructure, false},
	} {
		response := &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(tc.body))}
		_, err := decodeResponse(response, nil, Request{Method: "GET", Path: "/sys/health"})
		e := publicerr.Classify(err)
		if e.Owner() != tc.owner || strings.Contains(e.Error(), "SENTINEL") || (e.Reason() == "Secret store is sealed.") != tc.sealed {
			t.Fatal("service unavailable was falsely diagnosed as sealed", e)
		}
	}
	for _, code := range []string{"configuration", "response", "sealed", "request", "address", "trust", "token", "input", "limit", "delivery", "backup-unfinished", "backup-pending", "backup-receipt", "backup-setup", "backup-root-disabled"} {
		if e := refuse(code, nil); e.Owner() != publicerr.OwnerOperator || e.Retryable() {
			t.Fatal("store configuration got retry advice", code, e)
		}
	}
	if e := refuse("unknown", nil); e.Owner() != publicerr.OwnerInvariant || e.Retryable() {
		t.Fatal("unknown failure code was treated as caller input", e)
	}
	if e := publicerr.Classify(backupReceiptProblem("own-receipt")); e.Owner() != publicerr.OwnerOperator || e.Retryable() {
		t.Fatal("receipt storage needs operator repair", e)
	}
}
