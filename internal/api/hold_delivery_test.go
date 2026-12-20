package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

type holdDeliverySpy struct {
	apicontract.Observations
	caller  apicontract.Caller
	notices []model.HeldNotice
}

func (s *holdDeliverySpy) RecordHoldDelivery(_ context.Context, c apicontract.Caller, h []model.HeldNotice, _ time.Time) error {
	s.caller = c
	s.notices = append(s.notices, h...)
	return nil
}

type refusedHoldWriter struct{ *httptest.ResponseRecorder }

func (w refusedHoldWriter) Write(p []byte) (int, error) { return 0, io.ErrClosedPipe }

func TestHoldNoticeReceiptRequiresSuccessfulAnswerWrite(t *testing.T) {
	for _, mode := range []string{"agent", "browser", "failed-write"} {
		t.Run(mode, func(t *testing.T) {
			checkHoldNoticeReceipt(t, holdDeliveryCase{mode: mode, clientName: "oberth", wantName: "oberth"})
		})
	}
}

func TestHoldDeliveryClientNameBoundary(t *testing.T) {
	for _, test := range []struct{ name, input, want string }{
		{"empty", "", ""},
		{"64 UTF-8 bytes", strings.Repeat("é", 32), strings.Repeat("é", 32)},
		{"65 UTF-8 bytes", strings.Repeat("é", 32) + "a", ""},
		{"control", "example\u0085client", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkHoldNoticeReceipt(t, holdDeliveryCase{mode: "agent", clientName: test.input, wantName: test.want})
		})
	}
}

func TestOpenHoldReceiptRequiresSuccessfulChannelAnswer(t *testing.T) {
	for _, mode := range []string{"agent", "browser", "failed-write", "ordinary"} {
		t.Run(mode, func(t *testing.T) {
			checkHoldNoticeReceipt(t, holdDeliveryCase{mode: mode, clientName: "oberth", wantName: "oberth", startup: true})
		})
	}
}

var _ http.ResponseWriter = refusedHoldWriter{}

type holdDeliveryCase struct {
	mode, clientName, wantName string
	startup                    bool
}

func checkHoldNoticeReceipt(t *testing.T, test holdDeliveryCase) {
	t.Helper()
	spy := &holdDeliverySpy{}
	h := model.HeldNotice{RunID: "12345678", Step: "build", NodeID: "node", PodUID: "pod", Generation: 1}
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Observations = spy
		if test.startup {
			b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{OpenHoldDeliveries: []model.HeldNotice{h}}}
		} else {
			b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{HeldNotices: []model.HeldNotice{h}}}
		}
	})
	r := test.request()
	w := httptest.NewRecorder()
	if test.mode == "failed-write" {
		f.server.Handler().ServeHTTP(refusedHoldWriter{w}, r)
	} else {
		f.server.Handler().ServeHTTP(w, r)
		assertSuccess(t, w)
	}

	if test.mode != "agent" {
		if len(spy.notices) != 0 {
			t.Fatal("undelivered notice counted", spy.notices)
		}
		return
	}
	if len(spy.notices) != 1 || spy.notices[0] != h {
		t.Fatal(spy)
	}
	c := spy.caller
	wantDelivery := "wait"
	if test.startup {
		wantDelivery = "notice"
	}
	if got := [4]string{c.Agent, c.Host, c.ClientName, c.HoldDelivery}; got != [4]string{"lane", "box", test.wantName, wantDelivery} || c.LeaseSession == "" || c.ChannelWatch != test.startup {
		t.Fatal(spy)
	}
}

func (test holdDeliveryCase) request() *http.Request {
	meta := apicontract.ClientMetadata()
	if test.clientName == "" {
		delete(meta, apicontract.ClientInfoMeta)
	} else {
		meta[apicontract.ClientInfoMeta], _ = json.Marshal(map[string]string{"name": test.clientName, "version": "1"})
	}
	meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"bridge-session-0001"`)
	meta[apicontract.ClientAgentMeta] = json.RawMessage(`"lane"`)
	meta[apicontract.ClientHostMeta] = json.RawMessage(`"box"`)
	if test.mode == "browser" {
		meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
	}
	name, args := "run_wait", map[string]any{"id": "12345678", "until": "held"}
	if test.startup {
		name, args = "events_wait", map[string]any{"own": true, "snapshot": true}
		if test.mode != "ordinary" {
			meta[apicontract.ChannelWatchMeta] = json.RawMessage(`true`)
		}
	}
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": args, "_meta": meta})
	wire, _ := json.Marshal(apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params})
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(wire))
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", "application/json")
	var parsed apicontract.MCPRequest
	_ = json.Unmarshal(wire, &parsed)
	for name, values := range parsed.Headers() {
		r.Header[name] = values
	}
	return r
}
