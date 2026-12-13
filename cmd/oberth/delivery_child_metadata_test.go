package main

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/secretstore"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestScheduledMetadataSecretDeliveryRetries(t *testing.T) {
	parent, err := nativebinding.CronName(1, "nightly")
	if err != nil {
		t.Fatal(err)
	}
	f := newDeliveryFixtureFor(t, parent+"-123")
	client := f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(f.w.Namespace)
	w := f.w.DeepCopy()
	w.Labels[nativebinding.NativeCronLabel] = parent
	delete(w.Labels, nativebinding.RunLabel)
	delete(w.Annotations, nativebinding.RunIDAnnotation)
	if _, err = client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	handler := f.handler(t)
	before := deliveryRequest(t, handler, f.jwt, `{"path":"registry/value"}`)
	if before.Code != http.StatusServiceUnavailable || before.Header().Get("Retry-After") != "1" || before.Header().Get(secretstore.BrokerOutcomeHeader) != "capacity" {
		t.Fatal("metadata race terminated secret delivery", before.Code, before.Header())
	}
	receipts, err := f.o.c.logs.Deliveries(t.Context(), f.run.ID)
	if err != nil || len(receipts) != 0 {
		t.Fatal("pending metadata wrote delivery evidence", receipts, err)
	}
	w.Labels[nativebinding.RunLabel] = w.Name
	if _, err = client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	after := deliveryRequest(t, handler, f.jwt, `{"path":"registry/value"}`)
	if after.Code != http.StatusOK {
		t.Fatal("same Pod could not get its secret after repair", after.Code, after.Header())
	}
}

func TestScheduledMetadataSourceDeliveryRetries(t *testing.T) {
	parent, err := nativebinding.CronName(1, "nightly")
	if err != nil {
		t.Fatal(err)
	}
	f := newDeliveryFixtureFor(t, parent+"-123")
	client := f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(f.w.Namespace)
	w := f.w.DeepCopy()
	w.Labels[nativebinding.NativeCronLabel] = parent
	delete(w.Labels, nativebinding.RunLabel)
	delete(w.Annotations, nativebinding.RunIDAnnotation)
	if _, err = client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	descriptor := sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}
	admitted := f.run.Admission
	admitted.SourceBindings = []sourcecontract.Binding{{Descriptor: descriptor}}
	stages := 0
	server := sourcedelivery.New(sourcedelivery.Config{
		Budgets:      &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 1, WorkflowWaiters: 16},
		Authenticate: f.authentication(t).Authenticate, BeginDelivery: f.o.beginSourceDelivery, Now: f.o.c.clock.Now,
		Run: func(context.Context, string) (sourcedelivery.Run, error) {
			return sourcedelivery.Run{Namespace: w.Namespace, Workflow: w.Name, UID: string(w.UID), Admission: admitted}, nil
		},
		Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			stages++
			return sourcedelivery.Staged{Body: io.NopCloser(strings.NewReader("source")), Bytes: 6}, nil
		},
	})
	load := func() *httptest.ResponseRecorder {
		body, err := json.Marshal(sourcedelivery.LoadRequest{Locator: sourcecontract.ScheduledLocator, Descriptor: descriptor})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, sourcedelivery.LoadPath, strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer "+f.jwt)
		reply := httptest.NewRecorder()
		server.ServeHTTP(reply, request)
		return reply
	}
	before := load()
	if before.Code != http.StatusServiceUnavailable || before.Header().Get("Retry-After") == "" || stages != 0 {
		t.Fatal("metadata race did not defer source delivery", before.Code, stages)
	}
	w.Labels[nativebinding.RunLabel] = w.Name
	if _, err = client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	after := load()
	if after.Code != http.StatusOK || stages != 1 {
		t.Fatal("same Pod could not get source after repair", after.Code, stages)
	}
}

func TestScheduledMetadataSecretDeliveryKeepsNodeRefusal(t *testing.T) {
	parent, err := nativebinding.CronName(1, "nightly")
	if err != nil {
		t.Fatal(err)
	}
	f := newDeliveryFixtureFor(t, parent+"-123")
	w := f.w.DeepCopy()
	w.Labels[nativebinding.NativeCronLabel] = parent
	delete(w.Labels, nativebinding.RunLabel)
	delete(w.Annotations, nativebinding.RunIDAnnotation)
	if _, err = f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(w.Namespace).Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := f.pod.DeepCopy()
	p.Annotations["workflows.argoproj.io/node-name"] = "foreign"
	if _, err = f.o.cluster.Kube.CoreV1().Pods(p.Namespace).Update(t.Context(), p, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	response := deliveryRequest(t, f.handler(t), f.jwt, `{"path":"registry/value"}`)
	if response.Code != http.StatusForbidden || response.Header().Get(secretstore.BrokerOutcomeHeader) != "denied" || response.Header().Get("Retry-After") != "" {
		t.Fatal("missing metadata hid a permanent node refusal", response.Code, response.Header())
	}
	receipts, err := f.o.c.logs.Deliveries(t.Context(), f.run.ID)
	if err != nil || len(receipts) != 0 {
		t.Fatal("refused node wrote delivery evidence", receipts, err)
	}
}
