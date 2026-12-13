package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

type reviewTransport func(*http.Request) (*http.Response, error)

func (f reviewTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestReviewRegistryRequestHasDeadline(t *testing.T) {
	old := remote.DefaultTransport
	defer func() { remote.DefaultTransport = old }()
	bounded := true
	remote.DefaultTransport = reviewTransport(func(r *http.Request) (*http.Response, error) {
		_, ok := r.Context().Deadline()
		bounded = bounded && ok
		return &http.Response{StatusCode: 403, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("refused")), Request: r}, nil
	})
	ref, _ := name.NewTag("registry.invalid/team/image:v1.2.3")
	if err := pushRegistryIndex(context.Background(), ref, empty.Index, authn.Anonymous); err == nil || err.Error() != registryDenied.Error() {
		t.Fatal("wrong refusal")
	}
	if !bounded {
		t.Fatal("registry request has no deadline; slow response can hold the CLI indefinitely")
	}
}
func TestReviewRegistryTokenBodyBound(t *testing.T) {
	var written atomic.Int64
	var tokenURL string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"token":"`)
			chunk := strings.Repeat("x", 64<<10)
			for i := 0; i < 64; i++ {
				n, err := io.WriteString(w, chunk)
				written.Add(int64(n))
				if err != nil {
					return
				}
			}
			_, _ = io.WriteString(w, `"}`)
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+tokenURL+`",service="fixture"`)
		w.WriteHeader(401)
	}))
	defer s.Close()
	tokenURL = s.URL + "/token"
	host := strings.TrimPrefix(s.URL, "http://")
	ref, _ := name.NewTag(host + "/team/image:v1.2.3")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = pushRegistryIndex(ctx, ref, empty.Index, &authn.Basic{Username: "_json_key", Password: registryFixtureKey})
	if written.Load() > 2<<20 {
		t.Fatalf("token endpoint streamed %d bytes without an application body limit", written.Load())
	}
}
func TestReviewMissingPolicyValueRefusesAdmission(t *testing.T) {
	r := ownRequest(ownWorkflow(t, "build"), "build", model.TriggerBranch)
	r.Grants = policyGrants(r)
	p := ownPolicy()
	calls := 0
	p.SecretPresent = func(context.Context, admissioncontract.GrantEvidence) (bool, error) { calls++; return false, nil }
	prepared, err := argoworkflow.Prepare(t.Context(), r, p, ownHooks(t, r))
	if err == nil || prepared != nil {
		t.Fatalf("build admitted with both policy values missing; presence calls=%d", calls)
	}
}
