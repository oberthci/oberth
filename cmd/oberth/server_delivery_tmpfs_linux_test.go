//go:build linux

// These tests publish secrets into /dev/shm and require the Linux tmpfs boundary.

package main

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/secretstore"

	"io"

	"k8s.io/client-go/rest"

	auth "k8s.io/api/authentication/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBrokerAuthenticationFloodKeepsObservationAndDeliveryBounded(t *testing.T) {
	f := newDeliveryFixture(t)
	f.o.settings.SourceClientBurst = 3
	f.o.c.delivery.Access.Audience = f.o.c.storeWriter.Config.Audience
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		var reviews atomic.Int32
		clients, err := newClusterClients(&rest.Config{Host: "https://cluster.oberth.ci", ContentConfig: rest.ContentConfig{ContentType: "application/json", AcceptContentTypes: "application/json"}, Transport: brokerClusterTransport(t, f, entered, &reviews)})
		if err != nil {
			t.Fatal(err)
		}
		f.o.cluster = clients
		h := f.o.secretDeliveryHandler(f.o.brokerAuthentication().Authenticate)
		first := make(chan *httptest.ResponseRecorder, 1)
		go func() { first <- deliveryRequest(t, h, "unverified", `{"path":"registry/value"}`) }()
		<-entered
		for range 64 {
			r := deliveryRequest(t, h, "unverified", `{"path":"registry/value"}`)
			if r.Code != 503 || r.Header().Get("Retry-After") != "1" {
				t.Fatal("authentication overflow was not retryable", r.Code)
			}
		}
		if reviews.Load() != 1 {
			t.Fatal("flood reached Kubernetes", reviews.Load())
		}
		assertBrokerFloodObservation(t, f)
		client, err := secretstore.New(secretstore.Connection{URL: "https://broker.invalid", Transport: testTransport(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w.Result(), nil
		})})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		ran := false
		err = client.DeliverBroker(ctx, secretstore.Delivery{Parent: "/dev/shm", Token: []byte(f.jwt), Paths: []string{"registry/value"}, Run: func(context.Context, string) error { ran = true; return nil }})
		if err != nil || !ran {
			t.Fatal("legitimate delivery exceeded its retry bound", err)
		}
		if r := <-first; r.Code != 503 || r.Header().Get("Retry-After") != "1" {
			t.Fatal("stalled authentication exceeded its deadline", r.Code)
		}
	})
}

func brokerClusterTransport(t *testing.T, f deliveryFixture, entered chan struct{}, reviews *atomic.Int32) http.RoundTripper {
	t.Helper()
	return testTransport(func(r *http.Request) (*http.Response, error) {
		var value any
		switch {
		case strings.HasSuffix(r.URL.Path, "/tokenreviews"):
			var review auth.TokenReview
			if err := json.NewDecoder(r.Body).Decode(&review); err != nil {
				t.Error(err)
			}
			reviews.Add(1)
			if review.Spec.Token == "unverified" {
				if reviews.Load() == 1 {
					close(entered)
				}
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			value = &auth.TokenReview{Status: auth.TokenReviewStatus{Authenticated: true, Audiences: review.Spec.Audiences, User: auth.UserInfo{Username: "system:serviceaccount:" + f.pod.Namespace + ":step-account", Extra: map[string]auth.ExtraValue{"authentication.kubernetes.io/pod-name": {f.pod.Name}, "authentication.kubernetes.io/pod-uid": {string(f.pod.UID)}}}}}
		case strings.Contains(r.URL.Path, "/pods/"):
			value = f.pod
		default:
			value = f.w
		}
		body, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})
}

func assertBrokerFloodObservation(t *testing.T, f deliveryFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := f.o.cluster.Kube.CoreV1().Pods(f.pod.Namespace).Get(ctx, f.pod.Name, meta.GetOptions{}); err != nil {
		t.Fatal("broker flood delayed live Pod observation", err)
	}
	if _, err := f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(f.w.Namespace).Get(ctx, f.w.Name, meta.GetOptions{}); err != nil {
		t.Fatal("broker flood delayed live Workflow observation", err)
	}
}

func TestSecretDeliveryCapacityRefusalRetriesThenSucceeds(t *testing.T) {
	f := newDeliveryFixture(t)
	f.o.settings.SourceClientBurst = 3
	entered, release := make(chan struct{}), make(chan struct{})
	f.o.c.storeWriter.Client = capacityBlockingStore(t, f, entered, release)
	h := f.handler(t)
	first := make(chan int, 1)
	var workers sync.WaitGroup
	defer workers.Wait()
	workers.Go(func() { first <- deliveryRequest(t, h, f.jwt, `{"path":"registry/value"}`).Code })
	select {
	case <-entered:
	case code := <-first:
		t.Fatal("first request did not reach delivery", code)
	}
	var retry sync.Once
	defer retry.Do(func() { close(release) })
	client, err := secretstore.New(secretstore.Connection{URL: "https://broker.invalid", Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == 503 && w.Header().Get("Retry-After") == "1" {
			retry.Do(func() { close(release) })
		}
		return w.Result(), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// A file path is not needed: Fetch through DeliverBroker reaches the
	// actual capacity response and retries before calling Run.
	run := false
	err = client.DeliverBroker(t.Context(), secretstore.Delivery{Parent: "/dev/shm", Token: []byte(f.jwt), Paths: []string{"registry/value"}, Run: func(context.Context, string) error { run = true; return nil }})
	if err != nil || !run {
		t.Fatal("capacity refusal killed the step", err)
	}
	if code := <-first; code != 200 {
		t.Fatal("first delivery failed", code)
	}
	if r, err := f.o.c.logs.Infrastructure(t.Context(), f.run.ID); err != nil || len(r) != 0 {
		t.Fatal("capacity minted receipt", r, err)
	}
}

func capacityBlockingStore(t *testing.T, f deliveryFixture, entered, release chan struct{}) *secretstore.Client {
	t.Helper()
	var once sync.Once
	c, err := secretstore.New(secretstore.Connection{URL: "https://store.invalid", Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		once.Do(func() { close(entered); <-release })
		return f.backend.RoundTrip(r)
	})})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
