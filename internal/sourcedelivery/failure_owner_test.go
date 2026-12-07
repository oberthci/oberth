package sourcedelivery

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestSourceFailureDoesNotRelabelPolicyOrBugAsTemporary(t *testing.T) {
	for _, tc := range []struct {
		code   publicerr.Code
		status int
		retry  bool
	}{
		{publicerr.InvalidInput, 400, false}, {publicerr.Forbidden, 403, false}, {publicerr.Unavailable, 503, true}, {publicerr.Invariant, 500, false},
	} {
		w := httptest.NewRecorder()
		(&Server{}).failure(w, publicerr.New(tc.code, "private-SENTINEL", "private-remedy-SENTINEL", nil))
		if w.Code != tc.status || (w.Header().Get("Retry-After") != "") != tc.retry || strings.Contains(w.Body.String(), "SENTINEL") {
			t.Fatal("wrong source status or leaked inaccessible diagnosis", w.Code, w.Header(), w.Body.String())
		}
	}
}

func TestSourceProtocolCatchAllDoesNotBecomeCapacity(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
		retry  bool
		owner  publicerr.Owner
	}{
		{"invalid_request", 400, false, publicerr.OwnerAuthor}, {"forbidden", 403, false, publicerr.OwnerOperator}, {"unavailable", 503, true, publicerr.OwnerInfrastructure}, {"unknown", 500, false, publicerr.OwnerInvariant},
	} {
		w := httptest.NewRecorder()
		(&Server{}).failure(w, &Failure{Code: tc.code})
		if w.Code != tc.status || (w.Header().Get("Retry-After") != "") != tc.retry {
			t.Fatal("invalid protocol code was relabelled temporary", tc.code, w.Code, w.Header())
		}
		p := publicerr.Classify(&Failure{Code: tc.code})
		if p.Owner() != tc.owner || p.Retryable() != tc.retry {
			t.Fatal("protocol failure lost its owner", p)
		}
	}
}

func TestTerminalDeliveryKeepsFinalReceiptProtocolAndPrivateOwner(t *testing.T) {
	for _, code := range []publicerr.Code{publicerr.Forbidden, publicerr.Unavailable, publicerr.Invariant} {
		cause := publicerr.New(code, "private-SENTINEL", "Inspect the server diagnostics.", nil)
		terminal := &terminalFailure{cause}
		w := httptest.NewRecorder()
		(&Server{}).failure(w, terminal)
		if w.Code != 502 || w.Header().Get("Retry-After") != "" || strings.Contains(w.Body.String(), "SENTINEL") || publicerr.Classify(terminal).Owner() != cause.Owner() {
			t.Fatal("terminal delivery lost finality, privacy or cause ownership", w.Code, w.Header())
		}
	}
}
