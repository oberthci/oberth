package main

import (
	"context"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReleasedNativeAuthOutageKeepsHTTPRetry(t *testing.T) {
	for _, row := range []struct {
		name  string
		cause error
	}{
		{"service unavailable", apierrors.NewServiceUnavailable("private-SENTINEL")},
		{"throttled", apierrors.NewTooManyRequests("private-SENTINEL", 1)},
	} {
		for _, kind := range []string{"secret", "pod evidence"} {
			t.Run(row.name+"/"+kind, func(t *testing.T) {
				f := newDeliveryFixture(t)
				calls := 0
				k := sourcedelivery.KubernetesAuth{
					Review: func(context.Context, *auth.TokenReview) (*auth.TokenReview, error) { calls++; return nil, row.cause },
					Pod: func(context.Context, string, string) (*core.Pod, error) {
						t.Fatal("outage reached pod read")
						return nil, nil
					},
				}
				req := httptest.NewRequest(http.MethodPost, secretstore.BrokerPath, strings.NewReader(`{"path":"registry/value"}`))
				req.Header.Set("X-Vault-Token", f.jwt)
				handler := f.o.secretDeliveryHandler(k.Authenticate)
				if kind == "pod evidence" {
					req = httptest.NewRequest(http.MethodPost, sourcedelivery.PodEvidencePath, nil)
					req.Header.Set("Authorization", "Bearer "+f.jwt)
					handler = f.o.podEvidenceHandler(k.Authenticate)
				}
				reply := httptest.NewRecorder()
				handler.ServeHTTP(reply, req)
				if calls != 1 {
					t.Fatalf("TokenReview not reached: %d", calls)
				}
				if reply.Code != 503 || reply.Header().Get("Retry-After") != "1" {
					t.Fatalf("native auth outage lost released backpressure: HTTP %d Retry-After=%q", reply.Code, reply.Header().Get("Retry-After"))
				}
			})
		}
	}
}
