package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPodEvidenceRegistersOnlyVerifiedActiveArmedPods(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ordinary", "unarmed", "foreign-pod", "foreign-workflow", "terminal", "unauthenticated", "selectors", "write-failure"} {
		t.Run(mode, func(t *testing.T) {
			checkPodEvidenceRegistration(t, mode)
		})
	}
}

func checkPodEvidenceRegistration(t *testing.T, mode string) {
	t.Helper()
	f := newDeliveryFixtureWithArming(t, "pod-evidence", mode != "unarmed")
	f.o.c.diagnostic = io.Discard
	changePodEvidenceFixture(t, f, mode)
	body := ""
	if mode == "selectors" {
		body = `{"run_id":"foreign","pod_uid":"forged","delivered":true}`
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, sourcedelivery.PodEvidencePath, strings.NewReader(body))
	if mode != "unauthenticated" {
		request.Header.Set("Authorization", "Bearer "+f.jwt)
	}
	reply := httptest.NewRecorder()
	f.o.podEvidenceHandler(f.authentication(t).Authenticate).ServeHTTP(reply, request)
	want := http.StatusForbidden
	switch mode {
	case "ordinary":
		want = http.StatusNoContent
	case "unauthenticated":
		want = http.StatusUnauthorized
	case "selectors":
		want = http.StatusBadRequest
	case "write-failure":
		want = http.StatusServiceUnavailable
	}
	if reply.Code != want {
		t.Fatal("registration status", reply.Code, reply.Body.String())
	}
	if mode == "write-failure" {
		return
	}
	assertPodEvidenceRegistration(t, f, mode)
}

func changePodEvidenceFixture(t *testing.T, f deliveryFixture, mode string) {
	t.Helper()
	if mode == "foreign-pod" {
		pod := f.pod.DeepCopy()
		pod.UID = "replacement"
		_, err := f.o.cluster.Kube.CoreV1().Pods(pod.Namespace).Update(t.Context(), pod, meta.UpdateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	if mode == "foreign-workflow" {
		w := f.w.DeepCopy()
		w.UID = "replacement"
		_, err := f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(w.Namespace).Update(t.Context(), w, meta.UpdateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	if mode == "terminal" {
		r, err := f.o.c.store.Run(t.Context(), f.run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.o.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "write-failure" {
		refuseDeliveryReceiptWrites(t, f)
	}
}

func assertPodEvidenceRegistration(t *testing.T, f deliveryFixture, mode string) {
	t.Helper()
	receipts, err := f.o.c.logs.Deliveries(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mode != "ordinary" {
		if len(receipts) != 0 {
			t.Fatal("refused registration wrote evidence", receipts)
		}
		return
	}
	assertPodEvidenceReceipt(t, f, receipts)
	if err = f.o.c.logs.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := runlog.Open(t.Context(), f.logDir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	f.o.c.logs = reopened
	receipts, err = reopened.Deliveries(t.Context(), f.run.ID)
	if err != nil || len(receipts) != 1 || receipts[0].Uncertain {
		t.Fatal("receipt was not durable", receipts, err)
	}
}

func assertPodEvidenceReceipt(t *testing.T, f deliveryFixture, receipts []runlog.InfrastructureReceipt) {
	t.Helper()
	if len(receipts) != 1 || receipts[0].Kind != "pod" || !receipts[0].Delivered || receipts[0].PodUID != string(f.pod.UID) || receipts[0].WorkflowUID != string(f.w.UID) || receipts[0].Step != "" {
		t.Fatal("registration trusted selectors or lost identity", receipts)
	}

}

func TestPodEvidenceReturnsLivePodDeadline(t *testing.T) {
	f := newDeliveryFixtureWithArming(t, "pod-evidence", true)
	f.o.c.diagnostic = io.Discard
	pod := f.pod.DeepCopy()
	start := time.Date(2026, 12, 4, 6, 0, 0, 0, time.UTC)
	pod.Status.StartTime = new(meta.NewTime(start))
	pod.Spec.ActiveDeadlineSeconds = new(int64(180))
	if _, err := f.o.cluster.Kube.CoreV1().Pods(pod.Namespace).Update(t.Context(), pod, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, sourcedelivery.PodEvidencePath, nil)
	request.Header.Set("Authorization", "Bearer "+f.jwt)
	reply := httptest.NewRecorder()
	f.o.podEvidenceHandler(f.authentication(t).Authenticate).ServeHTTP(reply, request)
	want := start.Add(3 * time.Minute).Format(time.RFC3339Nano)
	if reply.Code != http.StatusNoContent || reply.Header().Get(sourcedelivery.PodDeadlineHeader) != want || reply.Header().Get(sourcedelivery.PodStartTimeHeader) != start.Format(time.RFC3339Nano) {
		t.Fatal("live Pod deadline missing from init acknowledgement", reply.Code, reply.Header())
	}
}
