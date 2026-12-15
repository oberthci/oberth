package client

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestStandingWatchClosedClientsReleaseSessions(t *testing.T) {
	b := fake.Bindings()
	var refs []string
	b.EventsWait.Handler = apicontract.HandlerFunc[apicontract.EventsWaitArgs, apicontract.EventResult](func(ctx context.Context, c apicontract.Caller, _ apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
		lock := model.IssueLock{SessionRef: c.LeaseSession}
		stateport.ObserveIssueSession(ctx, &lock)
		if lock.EndedAt != nil {
			t.Error("closed watch clients exhausted live session capacity")
		}
		refs = append(refs, c.LeaseSession)
		return func(context.Context) (apicontract.EventResult, error) {
			return apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{}, NextAfterID: 9}, TimedOut: true}, nil
		}, nil
	})
	transport := handlerTransport(server(t, b))
	for session := range 20 {
		c, err := New(Config{Options: Options{URL: "https://example.test", TokenFile: privateFile(t, "token", []byte("valid"))}, Transport: transport, Wait: func(context.Context, time.Duration) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := c.ObserveEvents(t.Context(), apicontract.EventsWaitArgs{Own: true}); err != nil {
				t.Fatal(err)
			}
		}
		c.Close()
		if len(refs) != 2*(session+1) || refs[2*session] == "" || refs[2*session] != refs[2*session+1] {
			t.Fatalf("closed clients exhausted server lifecycle capacity: session %d has unstable retention bucket", session+1)
		}
	}
}
