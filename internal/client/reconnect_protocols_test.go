package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestReconnectSentMutationsAcrossProtocols(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		for _, partial := range []bool{false, true} {
			for _, name := range []string{"run_cancel", "run_resume", "run_hold_exec", "promote", "issue_update", "secret_put"} {
				t.Run(name+map[bool]string{false: "/http1", true: "/http2"}[h2]+map[bool]string{false: "/read", true: "/partial"}[partial], func(t *testing.T) {
					checkSentMutationProtocol(t, name, h2, partial)
				})
			}
		}
	}
}

func checkSentMutationProtocol(t *testing.T, name string, h2, partial bool) {
	t.Helper()
	var received atomic.Int32
	var protocol atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		protocol.Store(int32(r.ProtoMajor))
		if partial {
			_, _ = io.CopyN(io.Discard, r.Body, 1)
		} else {
			_, _ = io.Copy(io.Discard, r.Body)
		}
		panic(http.ErrAbortHandler)
	}))
	s.EnableHTTP2 = h2
	s.StartTLS()
	defer s.Close()
	c, err := New(Config{Options: Options{URL: s.URL}, Transport: s.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if name == "secret_put" {
		_, err = c.PutSecret(t.Context(), apicontract.SecretPutArgs{Secret: "registry/key"}, []byte("fixture"))
	} else {
		d := definition(t, name)
		_, _, err = c.Call(t.Context(), d, json.RawMessage(`{"id":"12345678"}`))
	}
	want := int32(1)
	if h2 {
		want = 2
	}
	if err == nil || !IsOutcomeUnknown(err) || received.Load() != 1 || protocol.Load() != want {
		t.Fatalf("received=%d proto=%d error=%v", received.Load(), protocol.Load(), err)
	}
}
