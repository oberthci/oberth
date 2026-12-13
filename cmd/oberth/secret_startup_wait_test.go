//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/secretstore"
)

func TestSecretStepExpiredStartupDoesNotFetchSecrets(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set(secretstore.BrokerOutcomeHeader, "capacity")
		w.WriteHeader(http.StatusServiceUnavailable)
		cancel()
	}))
	defer server.Close()
	fixture := newDeliveryFixture(t)
	delivery := runtimeconfig.SecretDelivery{BrokerAddress: server.URL, BrokerServerName: "127.0.0.1", BrokerCAPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})), Access: runtimeconfig.SecretStoreAccess(storeConfiguration(fixture.o.c.config))}
	configuration, _ := json.Marshal(delivery)
	token := t.TempDir() + "/token"
	if err := os.WriteFile(token, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{runtimeconfig.SecretConfigEnv: string(configuration), runtimeconfig.SecretPathsEnv: `["registry/key"]`, runtimeconfig.SecretTokenEnv: token, runtimeconfig.SecretScratchEnv: "/dev/shm", runtimeconfig.HoldStartDeadlineEnv: "2000-01-01T00:00:00Z"}
	app := application{diagnostic: &bytes.Buffer{}, env: func(k string) string { return env[k] }}
	err := app.runSecretStep(ctx, installationRequest{args: []string{"unused"}}, nil, io.Discard)
	if !errors.Is(err, errSecretStartExpired) || requests.Load() != 0 {
		t.Fatalf("expired startup performed %d broker requests; err=%v; want startup timeout before delivery", requests.Load(), err)
	}
}
