package main

import (
	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktest "k8s.io/client-go/testing"
	"sync/atomic"
	"testing"
)

func TestBrokerVerifiedReadIsSingleAndRetryable(t *testing.T) {
	f := newDeliveryFixture(t)
	var gets atomic.Int32
	var refuse atomic.Bool
	f.o.cluster.Argo.(*wffake.Clientset).PrependReactor("get", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		gets.Add(1)
		if refuse.Load() {
			return true, nil, apierrors.NewTooManyRequests("busy", 1)
		}
		return false, nil, nil
	})
	h := f.handler(t)
	if r := deliveryRequest(t, h, f.jwt, `{"path":"registry/value"}`); r.Code != 200 || gets.Load() != 1 {
		t.Fatal("verified delivery read its Workflow more than once", r.Code, gets.Load())
	}
	refuse.Store(true)
	if r := deliveryRequest(t, h, f.jwt, `{"path":"registry/value"}`); r.Code != 503 || r.Header().Get("Retry-After") != "1" {
		t.Fatal("transient identity read was not retryable", r.Code)
	}
	refuse.Store(false)
	f.o.cluster.Argo.(*wffake.Clientset).PrependReactor("get", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(schema.GroupResource{Group: "argoproj.io", Resource: "workflows"}, f.w.Name)
	})
	if r := deliveryRequest(t, h, f.jwt, `{"path":"registry/value"}`); r.Code == 503 {
		t.Fatal("a missing Workflow was retried")
	}
}
