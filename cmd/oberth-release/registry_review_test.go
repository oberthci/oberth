package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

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
	old := remote.DefaultTransport
	defer func() { remote.DefaultTransport = old }()
	body := strings.NewReader(`{"token":"` + strings.Repeat("x", 4<<20) + `"}`)
	size := body.Len()
	remote.DefaultTransport = reviewTransport(func(r *http.Request) (*http.Response, error) {
		response := &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: http.NoBody, Request: r}
		if r.URL.Path == "/token" {
			response.StatusCode = http.StatusOK
			response.ContentLength = -1
			response.Body = io.NopCloser(body)
		} else {
			response.Header.Set("WWW-Authenticate", `Bearer realm="https://registry.invalid/token",service="fixture"`)
		}
		return response, nil
	})
	ref, _ := name.NewTag("registry.invalid/team/image:v1.2.3")
	err := pushRegistryIndex(t.Context(), ref, empty.Index, &authn.Basic{Username: "_json_key", Password: registryFixtureKey})
	if !errors.Is(err, registryDenied) {
		t.Fatal("oversized token did not return the fixed refusal", err)
	}
	if read := size - body.Len(); read == 0 || read > registryResponseLimit+1 {
		t.Fatalf("token response consumed %d bytes; want at most %d", read, registryResponseLimit+1)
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
