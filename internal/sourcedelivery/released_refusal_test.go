package sourcedelivery

import (
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"net/http/httptest"
	"testing"
)

func TestReleasedSourceFailureLeavesProducingDiagnosisIntact(t *testing.T) {
	for _, code := range []publicerr.Code{publicerr.Forbidden, publicerr.Unavailable, publicerr.Invariant} {
		cause := publicerr.New(code, "Configured boundary refused", "Inspect the boundary configuration.", apierrors.NewBadRequest("private-SENTINEL"))
		w := httptest.NewRecorder()
		(&Server{}).failure(w, cause)
		if w.Code != 503 || w.Header().Get("Retry-After") != "10" || w.Body.String() != `{"version":1,"code":"unavailable"}`+"\n" {
			t.Fatalf("released source protocol changed: %d %v %s", w.Code, w.Header(), w.Body.String())
		}
		p := publicerr.Classify(cause)
		if p.Code() != code || p.Reason() != "Configured boundary refused" {
			t.Fatal("producing diagnosis changed", p)
		}
	}
}
