package main

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"net/http"
	"testing"
)

func TestLogSourceCloseKeepsRenewedClient(t *testing.T) {
	f := newReadRotationFixture(t, "review source cleanup")
	expected := int64(1)
	closes := 0
	f.server.Config.SetKeepAlivesEnabled(false)
	f.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.TLS.PeerCertificates[0].SerialNumber.Int64() != expected {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": publicerr.Forbidden, "reason": "Caller credentials are invalid.", "remedy": "Reconnect with a current bearer or verified client certificate."})
			return
		}
		var wire struct {
			Params struct {
				Name      string
				Arguments json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Error(err)
			return
		}
		if wire.Params.Name == "run_logs" {
			var args apicontract.RunLogsArgs
			_ = json.Unmarshal(wire.Params.Arguments, &args)
			if !args.SourceClose {
				t.Error("not a source close")
			}
			closes++
			f.reply(w, apicontract.LogResult{}, false)
		} else {
			f.reply(w, apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunRunning}}, false)
		}
	})
	session := &flowSession{app: f.app, ctx: t.Context()}
	defer session.close()
	if err := session.invokeLog("run_get", map[string]any{"id": "12345678"}, nil); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.publish(2)
	expected = 2
	f.mu.Unlock()
	session.closeLogSource(apicontract.RunLogsArgs{ID: "12345678", NodeID: "node", Container: "main", SourceUID: "source", SourceOffset: new(int64(0))})
	if err := session.invokeLog("run_get", map[string]any{"id": "12345678"}, nil); err != nil {
		t.Fatalf("main reader failed after cleanup renewed credentials: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if closes != 1 {
		t.Fatalf("source closes=%d", closes)
	}
}
