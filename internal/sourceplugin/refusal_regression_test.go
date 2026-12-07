package sourceplugin

import (
	"fmt"
	"github.com/oberthci/oberth/internal/publicerr"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRefusalSourceHTTPStatusRequiresEvidenceBeforeRetry(t *testing.T) {
	for _, status := range []int{201, 204, 301, 302, 400, 401, 403, 404, 405, 408, 409, 415, 422, 429, 499, 500, 501, 502, 503, 504, 505, 599} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			err := responseFailure(&http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("private-SENTINEL"))})
			if err == nil {
				t.Fatal("HTTP refusal became allow")
			}
			e := publicerr.Classify(err)
			temporary := map[int]bool{408: true, 429: true, 502: true, 503: true, 504: true}[status]
			checkSourceHTTPRefusal(t, status, e, temporary)
			if status == 404 && !strings.Contains(e.Reason(), "404") {
				t.Fatal("endpoint status hidden", e)
			}
		})
	}
	if err := responseStatus(200); err != nil {
		t.Fatal("success refused", err)
	}
	e := publicerr.Classify(responseFailure(&http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(`{"code":"configuration"}`))}))
	if e.Owner() != publicerr.OwnerOperator || e.Retryable() || e.Reason() != reasonConfig {
		t.Fatal("configuration contract changed", e)
	}
}

func checkSourceHTTPRefusal(t *testing.T, status int, e *publicerr.Error, temporary bool) {
	t.Helper()
	if e.Retryable() != temporary || (!temporary && strings.Contains(e.Remedy(), "Retry the step")) {
		t.Fatalf("HTTP %d: owner=%s retryable=%v reason=%q remedy=%q", status, e.Owner(), e.Retryable(), e.Reason(), e.Remedy())
	}
	if len(e.Reason()) > 40 || e.Remedy() == "" || len(e.Remedy()) > 120 || strings.Contains(e.Error(), "SENTINEL") {
		t.Fatal("invalid public diagnosis", e)
	}
}
