package main

import (
	"context"
	"io"

	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

type stalledDeliveryBody struct {
	entered chan<- struct{}
	release <-chan struct{}
}

func (b stalledDeliveryBody) Read([]byte) (int, error) {
	b.entered <- struct{}{}
	<-b.release
	return 0, io.EOF
}
func (stalledDeliveryBody) Close() error { return nil }

func TestSlowUnauthenticatedOtherNamespaceRequestsDoNotTakeDeliverySlots(t *testing.T) {
	f := newDeliveryFixture(t)
	f.o.settings.SourceClientBurst = 3
	h := f.handler(t)
	entered, release, done := make(chan struct{}, 33), make(chan struct{}), make(chan struct{}, 33)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer close(release)
	for range 33 {
		workers.Go(func() {
			r := httptest.NewRequestWithContext(t.Context(), "POST", secretstore.BrokerPath, stalledDeliveryBody{entered, release})
			r.Header.Set("X-Vault-Token", "unverified-other-namespace")
			h.ServeHTTP(httptest.NewRecorder(), r)
			done <- struct{}{}
		})
		// The old code returns from overflow without reading. Both outcomes
		// allow this test to reach the legitimate request and decide there.
		select {
		case <-entered:
		case <-done:
		}
	}
	if reply := deliveryRequest(t, h, f.jwt, `{"path":"registry/value"}`); reply.Code != 200 {
		t.Fatal("unauthenticated bodies blocked verified delivery", reply.Code)
	}
}

func TestSlowTokenReviewsDoNotTakeDeliverySlots(t *testing.T) {
	f := newDeliveryFixture(t)
	f.o.settings.SourceClientBurst = 3
	authenticate := f.authentication(t).Authenticate
	entered, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 1)
	identityEntered, identityRelease := make(chan struct{}), make(chan struct{})
	releaseIdentity := sync.OnceFunc(func() { close(identityRelease) })
	var identity sync.Once
	f.o.cluster.Argo.(*wffake.Clientset).PrependReactor("get", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		identity.Do(func() { close(identityEntered); <-identityRelease })
		return false, nil, nil
	})
	h := f.o.secretDeliveryHandler(func(ctx context.Context, jwt string) (sourcedelivery.Caller, error) {
		if jwt == "unverified" {
			entered <- struct{}{}
			<-release
			return sourcedelivery.Caller{}, &sourcedelivery.Failure{Code: "unauthenticated"}
		}
		return authenticate(ctx, jwt)
	})
	var workers sync.WaitGroup
	defer workers.Wait()
	defer close(release)
	defer releaseIdentity()
	first := make(chan int, 1)
	workers.Go(func() { first <- deliveryRequest(t, h, f.jwt, `{"path":"registry/value"}`).Code })
	select {
	case <-identityEntered:
	case code := <-first:
		t.Fatal("verified request did not reach Workflow identity", code)
	}
	workers.Go(func() { deliveryRequest(t, h, "unverified", `{"path":"registry/value"}`); done <- struct{}{} })
	select {
	case <-entered:
	case <-done:
		t.Fatal("a delivery slot blocked independent authentication")
	}
	// Authentication has its own single occupied slot. The already verified
	// request can still finish while this unrelated review is stalled.
	releaseIdentity()
	if code := <-first; code != 200 {
		t.Fatal("unverified review held a delivery slot", code)
	}
}

func TestSecretDeliveryCapacityIsBoundedPerPodAndRun(t *testing.T) {
	s := deliverySlots{limit: 8, pods: map[string]int{}, runs: map[string]int{}}
	r := runlog.InfrastructureReceipt{RunID: "one", PodUID: "one"}
	if !s.acquire(r) || s.acquire(r) {
		t.Fatal("Pod capacity unbounded")
	}
	for _, uid := range []string{"two", "three", "four"} {
		r.PodUID = uid
		if !s.acquire(r) {
			t.Fatal("run refused early")
		}
	}
	r.PodUID = "five"
	if s.acquire(r) {
		t.Fatal("run capacity unbounded")
	}
	r.RunID = "another"
	if !s.acquire(r) {
		t.Fatal("one run monopolized global capacity")
	}
	s.release(r)
	if !s.acquire(r) {
		t.Fatal("released capacity leaked")
	}
	for _, id := range []string{"six", "seven", "eight"} {
		r.RunID, r.PodUID = id, id
		if !s.acquire(r) {
			t.Fatal("global cap refused early")
		}
	}
	r.RunID, r.PodUID = "nine", "nine"
	if s.acquire(r) {
		t.Fatal("global capacity unbounded")
	}
}

func TestSecretDeliveryRejectsWorkflowOutsidePipelineNamespace(t *testing.T) {
	f := newDeliveryFixture(t)
	w, p := f.w.DeepCopy(), f.pod.DeepCopy()
	w.Namespace, p.Namespace = "another-namespace", "another-namespace"
	if _, err := f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(w.Namespace).Create(t.Context(), w, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	who := sourcedelivery.Caller{Namespace: w.Namespace, Workflow: w.Name, UID: string(w.UID), Pod: p}
	if _, err := f.o.deliveryIdentity(t.Context(), who); err == nil {
		t.Fatal("foreign namespace selected a delivery identity")
	}
	h := f.o.secretDeliveryHandler(func(context.Context, string) (sourcedelivery.Caller, error) { return who, nil })
	if reply := deliveryRequest(t, h, f.jwt, `{"path":"registry/value"}`); reply.Code != 403 || strings.Contains(reply.Body.String(), "private-fixture") {
		t.Fatal("foreign namespace reached delivery", reply.Code)
	}
}
