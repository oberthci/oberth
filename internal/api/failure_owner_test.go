package api_test

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAuthenticationFailureOwnershipDoesNotLeakStoreObjects(t *testing.T) {
	for _, tc := range []struct {
		cause        error
		code         int
		owner, retry string
	}{
		{syscall.EACCES, 503, "operator", ""},
		{publicerr.Dependency("Private store", syscall.EACCES), 503, "operator", ""},
		{context.DeadlineExceeded, 503, "infrastructure", "1"},
		{publicerr.New(publicerr.Unavailable, "private-store-SENTINEL", "private-remedy-SENTINEL", nil).WithOwner(publicerr.OwnerOperator), 503, "operator", ""},
		{publicerr.New(publicerr.Unavailable, "private-store-SENTINEL", "private-remedy-SENTINEL", nil), 503, "infrastructure", "1"},
		{errors.New("private-store-SENTINEL"), 500, "invariant", ""},
	} {
		f := setup(t, nil)
		f.auth.Set(apicontract.Caller{}, tc.cause)
		w := request(f, "GET", "/api/status", nil)
		if w.Code != tc.code || w.Header().Get("Retry-After") != tc.retry || !strings.Contains(w.Body.String(), `"owner":"`+tc.owner+`"`) || strings.Contains(w.Body.String(), "SENTINEL") {
			t.Fatal("wrong authentication owner/disclosure/retry", w.Code, w.Header(), w.Body.String())
		}
	}
}
