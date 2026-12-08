package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
)

func TestReleasedStepStore503DiagnosisAndStatus(t *testing.T) {
	for _, operation := range []string{"login", "read"} {
		t.Run(operation, func(t *testing.T) {
			f := newDeliveryFixture(t)
			f.backend.Fail = "/auth/" + f.o.c.storeWriter.Config.AuthMount + "/login"
			if operation == "read" {
				f.backend.Fail = "/" + f.o.c.storeWriter.Config.Mount + "/steps/step-account/registry/value"
			}
			server := httptest.NewTLSServer(f.handler(t))
			t.Cleanup(server.Close)
			client, err := secretstore.New(secretstore.Connection{URL: server.URL, Transport: server.Client().Transport})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.Close)
			status, err := client.JSON(t.Context(), secretstore.Request{Method: http.MethodPost, Path: strings.TrimPrefix(secretstore.BrokerPath, "/v1"), Token: []byte(f.jwt), Body: secretstore.BrokerRequest{Path: "registry/value"}}, nil)
			p := publicerr.Classify(err)
			if status != 503 || p.Code() != publicerr.Unavailable || p.Reason() != "Secret store is sealed." || p.Remedy() != "An administrator runs oberth unseal, then retry." {
				t.Fatalf("released step-store refusal changed: HTTP %d %v", status, p)
			}
			receipts, err := f.o.c.logs.Infrastructure(t.Context(), f.run.ID)
			if err != nil || len(receipts) != 1 || receipts[0].Delivered {
				t.Fatal("store refusal lost durable failure receipt", receipts, err)
			}
			f.assertDiagnosis(t, receipts)
		})
	}
}
