package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRegistryTransportStallsAndCancellation(t *testing.T) {
	for _, which := range []string{"header", "body", "cancel"} {
		t.Run(which, func(t *testing.T) { synctest.Test(t, func(t *testing.T) { assertRegistryStall(t, which) }) })
	}
}
func assertRegistryStall(t *testing.T, which string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := time.Now() //nolint:forbidigo // synctest owns this clock.
	base := reviewTransport(func(r *http.Request) (*http.Response, error) {
		if which == "header" {
			<-r.Context().Done()
			return nil, errors.New(registryFixtureKey)
		}
		reader, writer := io.Pipe()
		go func() { <-r.Context().Done(); _ = writer.CloseWithError(errors.New("fixture-bearer-token")) }()
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: reader, ContentLength: -1}, nil
	})
	if which == "cancel" {
		time.AfterFunc(time.Second, cancel)
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://registry.invalid/token", nil)
	response, err := newRegistryTransport(base).RoundTrip(request)
	if err == nil {
		_, err = io.ReadAll(response.Body)
		_ = response.Body.Close()
	}
	if err == nil || err.Error() != registryDenied.Error() {
		t.Fatal("unbounded or private refusal", err)
	}
	want := 30 * time.Second
	if which == "cancel" {
		want = time.Second
	}
	elapsed := time.Since(started) //nolint:forbidigo // synctest owns this clock.
	if elapsed != want {
		t.Fatal("wrong request lifetime", elapsed)
	}
}

func TestRegistryTransportBoundsSuccessAndErrorBodies(t *testing.T) {
	for _, status := range []int{200, 403} {
		for _, declared := range []bool{false, true} {
			base := reviewTransport(func(*http.Request) (*http.Response, error) {
				length := int64(-1)
				if declared {
					length = registryResponseLimit + 1
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), ContentLength: length, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", registryResponseLimit+1)))}, nil
			})
			request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://registry.invalid/token", nil)
			response, err := newRegistryTransport(base).RoundTrip(request)
			if err == nil {
				_, err = io.ReadAll(response.Body)
				_ = response.Body.Close()
			}
			if err == nil || err.Error() != registryDenied.Error() {
				t.Fatal("oversized response accepted", status, declared, err)
			}
		}
	}
}

func TestRegistryTransportSeparatesUploadBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		native := newRegistryTransport(http.DefaultTransport).(registryTransport)
		if native.base.(*http.Transport).ResponseHeaderTimeout != 30*time.Second {
			t.Fatal("unbounded response headers")
		}
		started := time.Now() //nolint:forbidigo // synctest owns this clock.
		base := reviewTransport(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			if !ok || deadline.Sub(started) != 15*time.Minute {
				t.Fatal("blob upload inherited control budget")
			}
			return &http.Response{StatusCode: 202, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodPatch, "https://registry.invalid/opaque/upload/id", strings.NewReader("blob"))
		response, err := newRegistryTransport(base).RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
	})
}

func TestRegistryTransportBudgetsEachLargeUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := reviewTransport(func(r *http.Request) (*http.Response, error) {
			n, err := io.Copy(io.Discard, r.Body)
			if err != nil || n != 2<<20 {
				t.Fatal("large request body was limited", n, err)
			}
			time.Sleep(45 * time.Second) //nolint:forbidigo // synctest owns this clock.
			if err := r.Context().Err(); err != nil {
				t.Fatal("upload exceeded the control budget", err)
			}
			return &http.Response{StatusCode: http.StatusAccepted, Header: make(http.Header), Body: http.NoBody}, nil
		})
		transport := newRegistryTransport(base)
		for range 2 {
			request, _ := http.NewRequestWithContext(t.Context(), http.MethodPatch, "https://registry.invalid/opaque/upload", strings.NewReader(strings.Repeat("x", 2<<20)))
			response, err := transport.RoundTrip(request)
			if err != nil {
				t.Fatal("independent upload was refused", err)
			}
			_ = response.Body.Close()
		}
	})
}
