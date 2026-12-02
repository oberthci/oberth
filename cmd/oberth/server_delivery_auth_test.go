package main

import (
	"context"

	"errors"
	"fmt"

	"net/http/httptest"

	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"

	"github.com/oberthci/oberth/internal/sourcedelivery"

	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/flowcontrol"
)

func TestBrokerIdentityReadsUseDedicatedClients(t *testing.T) {
	f := newDeliveryFixture(t)
	f.authentication(t)
	f.o.c.delivery.Access.Audience = f.o.c.storeWriter.Config.Audience
	f.o.cluster.deliveryReview, f.o.cluster.deliveryKube, f.o.cluster.deliveryArgo = f.o.cluster.Kube, f.o.cluster.Kube, f.o.cluster.Argo
	f.o.cluster.Kube, f.o.cluster.Argo = kubefake.NewClientset(), wffake.NewSimpleClientset()
	caller, err := f.o.brokerAuthentication().Authenticate(t.Context(), f.jwt)
	if err != nil {
		t.Fatal("broker authentication used live observer client", err)
	}
	identity, err := f.o.deliveryIdentity(t.Context(), caller)
	if err != nil || identity.RunID != f.run.ID {
		t.Fatal("broker Workflow identity used live observer client", identity, err)
	}
}

func TestBrokerAuthenticationHasTenSecondDeadline(t *testing.T) {
	f := newDeliveryFixture(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		authenticate := f.o.boundedDeliveryAuthentication(func(ctx context.Context, _ string) (sourcedelivery.Caller, error) {
			<-ctx.Done()
			return sourcedelivery.Caller{}, ctx.Err()
		})
		done := make(chan error, 1)
		go func() { _, err := authenticate(ctx, "192.0.2.1", "unverified"); done <- err }()
		bound := time.NewTimer(11 * time.Second)
		defer bound.Stop()
		select {
		case err := <-done:
			var failure *sourcedelivery.Failure
			if !errors.As(err, &failure) || failure.Code != "unavailable" {
				t.Fatal("authentication deadline was not retryable", err)
			}
		case <-bound.C:
			t.Fatal("authentication exceeded ten-second bound")
		}
	})
}

func TestBrokerIdentityClientsHaveTheirOwnSharedBudget(t *testing.T) {
	t.Parallel()
	c, err := newClusterClients(&rest.Config{Host: "https://cluster.oberth.ci"})
	if err != nil {
		t.Fatal(err)
	}
	review := c.deliveryReview.AuthenticationV1().RESTClient().GetRateLimiter()
	kube := c.deliveryKube.CoreV1().RESTClient().GetRateLimiter()
	argo := c.deliveryArgo.ArgoprojV1alpha1().RESTClient().GetRateLimiter()
	live := c.Kube.CoreV1().RESTClient().GetRateLimiter()
	if kube != argo || kube == live || review == live || review == kube || review.QPS() != deliveryReviewQPS || kube.QPS() != deliveryReadQPS {
		t.Fatal("broker review and verified reads do not have separate budgets")
	}
	acceptBurst(t, review, deliveryReviewBurst, "broker review burst refused early")
	if review.TryAccept() {
		t.Fatal("broker review burst unbounded")
	}
	acceptBurst(t, argo, deliveryReadBurst, "unverified reviews consumed verified read capacity")
	acceptBurst(t, live, serverClientBurst, "broker consumed live observation capacity")
}

func acceptBurst(t *testing.T, limiter flowcontrol.RateLimiter, burst int, refused string) {
	t.Helper()
	for range burst {
		if !limiter.TryAccept() {
			t.Fatal(refused)
		}
	}
}

func TestBrokerInvalidTokenCoolsDownItsAddress(t *testing.T) {
	f := newDeliveryFixture(t)
	now := time.Unix(1_800_000_000, 0)
	f.o.c.clock.Now = func() time.Time { return now }
	var calls atomic.Int32
	valid := false
	authenticate := f.o.boundedDeliveryAuthentication(func(context.Context, string) (sourcedelivery.Caller, error) {
		calls.Add(1)
		if valid {
			return sourcedelivery.Caller{UID: "pod-uid"}, nil
		}
		return sourcedelivery.Caller{}, &sourcedelivery.Failure{Code: "unauthenticated"}
	})
	try := func(remote string) int32 {
		before := calls.Load()
		_, _ = authenticate(t.Context(), remote, "token")
		return calls.Load() - before
	}
	for _, wait := range []time.Duration{30, 60, 120, 240, 300, 300} {
		if try("10.0.0.1") != 1 {
			t.Fatal("expired cooldown still refused the address", wait*time.Second)
		}
		now = now.Add(wait*time.Second - time.Second)
		if try("10.0.0.1") != 0 || try("10.0.0.2") != 1 {
			t.Fatal("cooldown did not refuse only the address without an API call", wait*time.Second)
		}
		now = now.Add(time.Second)
	}
	valid = true
	if try("10.0.0.1") != 1 {
		t.Fatal("valid token after the cooldown was refused")
	}
	valid = false
	try("10.0.0.1")
	now = now.Add(deliveryCooldown)
	if try("10.0.0.1") != 1 {
		t.Fatal("valid token did not reset the cooldown")
	}
}

// The cooldown names the Pod the watch held at the address when the invalid
// token arrived; it answers the client's retryable 503, never 403.
func TestBrokerCooldownNamesThePodAtItsAddress(t *testing.T) {
	f := newDeliveryFixture(t)
	now := time.Unix(1_800_000_000, 0)
	f.o.c.clock.Now = func() time.Time { return now }
	at := map[string]string{"10.0.0.1": "flooder"}
	f.o.podAt = func(ip string) string { return at[ip] }
	var calls atomic.Int32
	authenticate := f.o.boundedDeliveryAuthentication(func(context.Context, string) (sourcedelivery.Caller, error) {
		calls.Add(1)
		return sourcedelivery.Caller{}, &sourcedelivery.Failure{Code: "unauthenticated"}
	})
	try := func(remote string) (int32, *httptest.ResponseRecorder) {
		before := calls.Load()
		_, err := authenticate(t.Context(), remote, "token")
		w := httptest.NewRecorder()
		secretDeliveryRefusal(w, err)
		return calls.Load() - before, w
	}
	try("10.0.0.1")
	if n, w := try("10.0.0.1"); n != 0 || w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Fatal("cooled Pod was not answered a retryable 503 without an API call", n, w.Code)
	}
	at["10.0.0.1"] = ""
	if n, _ := try("10.0.0.1"); n != 0 {
		t.Fatal("an address without a known Pod escaped its Pod's cooldown")
	}
	at["10.0.0.1"] = "successor"
	if n, _ := try("10.0.0.1"); n != 1 {
		t.Fatal("a newer Pod on a recycled address inherited the cooldown")
	}
	if n, _ := try("10.0.0.1"); n != 0 {
		t.Fatal("the newer Pod's own invalid token was not cooled")
	}
	try("10.0.0.2")
	at["10.0.0.2"] = "later"
	if n, _ := try("10.0.0.2"); n != 0 {
		t.Fatal("an address without a Pod lost its address cooldown")
	}
}

func TestBrokerCooldownTableForgetsOldestWhenFull(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	gate := &deliveryAuthGate{limit: 1, now: func() time.Time { return now }, remotes: map[string]struct{}{}, refused: map[string]deliveryRefusal{}}
	invalid := &sourcedelivery.Failure{Code: "unauthenticated"}
	for n := range deliveryCooldownAddresses + 1 {
		remote := fmt.Sprint("10.1.", n/256, ".", n%256)
		if gate.acquire(remote, "") != nil {
			t.Fatal("fresh address refused", remote)
		}
		gate.release(remote, "", invalid)
		now = now.Add(time.Millisecond)
	}
	_, first := gate.refused["10.1.0.0"]
	_, second := gate.refused["10.1.0.1"]
	if len(gate.refused) != deliveryCooldownAddresses || first || !second {
		t.Fatal("cooldown table did not forget only its oldest address", len(gate.refused))
	}
}
