package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

func TestBrokerIdentityFailuresRequirePositiveTransientEvidence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		retry bool
	}{
		{"trust", fmt.Errorf("private-SENTINEL: %w", x509.UnknownAuthorityError{}), false},
		{"hostname", x509.HostnameError{Certificate: &x509.Certificate{}, Host: "private-SENTINEL"}, false},
		{"client", &url.Error{Op: "Get", URL: "private-SENTINEL", Err: errors.New("bad client configuration")}, false},
		{"unknown", errors.New("private-SENTINEL"), false},
		{"throttle", apierrors.NewTooManyRequests("private-SENTINEL", 1), true},
		{"outage", apierrors.NewServiceUnavailable("private-SENTINEL"), true},
		{"timeout", fmt.Errorf("read: %w", context.DeadlineExceeded), true},
		{"pending", argojob.ErrDeliveryNodePending, true},
		{"metadata", argojob.ErrDeliveryMetadataPending, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := brokerIdentityFailure(tc.cause)
			w := httptest.NewRecorder()
			secretDeliveryRefusal(w, err)
			checkIdentityResponse(t, w, tc.retry)
			if !tc.retry {
				p := publicerr.Classify(err)
				if !errors.Is(err, tc.cause) || !strings.Contains(p.Remedy(), "operator") || !strings.Contains(p.Remedy(), "trust") || strings.Contains(p.Error(), "SENTINEL") {
					t.Fatal("identity repair guidance or private cause lost", p)
				}
			}
		})
	}
}

func checkIdentityResponse(t *testing.T, w *httptest.ResponseRecorder, retry bool) {
	t.Helper()
	status, outcome, hint := http.StatusBadGateway, "identity", ""
	if retry {
		status, outcome, hint = http.StatusServiceUnavailable, "capacity", "1"
	}
	if w.Code != status || w.Header().Get(secretstore.BrokerOutcomeHeader) != outcome || w.Header().Get("Retry-After") != hint || w.Body.Len() != 0 {
		t.Fatal("identity response", w.Code, w.Header(), w.Body.String())
	}
}

func TestVerifiedIdentityFailuresShareSecretAndPodEvidenceBoundary(t *testing.T) {
	for _, pod := range []bool{false, true} {
		for _, retry := range []bool{false, true} {
			t.Run(fmt.Sprintf("pod=%t/retry=%t", pod, retry), func(t *testing.T) { checkVerifiedIdentityFailure(t, pod, retry) })
		}
	}
}

func checkVerifiedIdentityFailure(t *testing.T, pod, retry bool) {
	t.Helper()
	f := newDeliveryFixtureWithArming(t, "identity-boundary", true)
	f.o.c.diagnostic = io.Discard
	cause := fmt.Errorf("private-SENTINEL: %w", x509.UnknownAuthorityError{})
	if retry {
		cause = apierrors.NewTooManyRequests("private-SENTINEL", 1)
	}
	f.o.cluster.Argo.(*wffake.Clientset).PrependReactor("get", "workflows", func(ktest.Action) (bool, runtime.Object, error) { return true, nil, cause })
	var w *httptest.ResponseRecorder
	if pod {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, sourcedelivery.PodEvidencePath, nil)
		request.Header.Set("Authorization", "Bearer "+f.jwt)
		w = httptest.NewRecorder()
		f.o.podEvidenceHandler(f.authentication(t).Authenticate).ServeHTTP(w, request)
	} else {
		w = deliveryRequest(t, f.handler(t), f.jwt, `{"path":"registry/value"}`)
	}
	checkIdentityResponse(t, w, retry)
	rows, err := f.o.c.logs.Deliveries(t.Context(), f.run.ID)
	if err != nil || len(rows) != 0 {
		t.Fatal("failed identity wrote delivery evidence", rows, err)
	}
}
