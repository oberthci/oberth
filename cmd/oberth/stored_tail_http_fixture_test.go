package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

type storedTailWebReceipt struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

func storedTailWebServer(t *testing.T, f *heldStatusFixture, caller apicontract.Caller) *api.Server {
	t.Helper()
	f.owner.service = f.svc
	bindings := f.svc.Bindings()
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	clock := apifake.NewClock()
	server, err := api.New(api.Config{Registry: registry, Views: f.svc.Views(), Auth: apifake.NewAuth(caller), Runtime: clock.Runtime(), Classify: publicerr.Classify, Diagnostics: &apifake.Diagnostics{}, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Streams: serverStreams{f.owner}, Enroll: &apifake.Handler[model.InviteRedemption, model.InviteCertificate]{}, Observations: apifake.NewObservations(bindings, clock.Now, clock.Nonce)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return server
}

func storedTailWebRead(t *testing.T, server *api.Server, path string) storedTailWebReceipt {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if strings.Contains(reply.Body.String(), "private") {
		t.Fatal("private diagnostic escaped", reply.Body.String())
	}
	return storedTailWebReceipt{Status: reply.Code, Body: json.RawMessage(reply.Body.Bytes())}
}
