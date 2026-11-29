package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
)

type slowDelivery struct{ started, expired, release chan struct{} }

func newSlowDelivery() *slowDelivery {
	return &slowDelivery{make(chan struct{}), make(chan struct{}), make(chan struct{})}
}

func (s *slowDelivery) wait(ctx context.Context) error {
	close(s.started)
	<-ctx.Done()
	close(s.expired)
	<-s.release
	return ctx.Err()
}

func TestRV1TaskReadDeliversDeadlineBeforeSlowDependencyReturns(t *testing.T) {
	for _, method := range []string{"tools/call", "tasks/get", "tasks/update", "tasks/cancel"} {
		for _, drain := range []bool{false, true} {
			t.Run(method+"/drain="+strconv.FormatBool(drain), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					slow := newSlowDelivery()
					hooks := &taskHooks{
						Create: func(ctx context.Context, _ apicontract.Caller, _ string, _ json.RawMessage) (apicontract.Task, error) {
							return apicontract.Task{}, slow.wait(ctx)
						},
						Read: func(ctx context.Context, _ apicontract.Caller, _ string, _ bool) (apicontract.Task, error) {
							return apicontract.Task{}, slow.wait(ctx)
						},
					}
					f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Runtime.Now, c.Observations = testNow, hooks })
					params := map[string]any{"taskId": "observer-one"}
					if method == "tools/call" {
						params = map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678", "timeout_s": 86400}}
					}
					assertBoundedDelivery(t, f, slow, deliveryCheck{deliveryRequest(method, params), drain})
					if method != "tasks/cancel" && hooks.Cancels.Load() != 0 {
						t.Fatal("HTTP expiry cancelled the durable observation")
					}
				})
			})
		}
	}
}

type slowDecision struct {
	slow    *slowDelivery
	prepare bool
}

func (s *slowDecision) Prepare(ctx context.Context, _ apicontract.Caller, _ apicontract.RunNextArgs) (apicontract.Call[apicontract.RunDecision], error) {
	if s.slow != nil && s.prepare {
		return nil, s.slow.wait(ctx)
	}
	return func(ctx context.Context) (apicontract.RunDecision, error) {
		if s.slow != nil {
			return apicontract.RunDecision{}, s.slow.wait(ctx)
		}
		return decisionTarget(), nil
	}, nil
}

func TestRV1DecisionDeliversDeadlineBeforeSlowDependencyReturns(t *testing.T) {
	for _, answer := range []bool{false, true} {
		for _, prepare := range []bool{false, true} {
			for _, drain := range []bool{false, true} {
				t.Run("answer="+strconv.FormatBool(answer)+"/prepare="+strconv.FormatBool(prepare)+"/drain="+strconv.FormatBool(drain), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) { checkDecisionDelivery(t, answer, prepare, drain) })
				})
			}
		}
	}
}

func checkDecisionDelivery(t *testing.T, answer, prepare, drain bool) {
	t.Helper()
	h := &slowDecision{prepare: prepare}
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) { c.Runtime.Now, b.RunNext.Handler = testNow, h })
	params := map[string]any{"name": "run_next", "arguments": map[string]string{"id": decisionTarget().RunID}}
	if answer {
		params["requestState"] = decisionState(t, decisionRequest(f, decisionTarget().RunID, "", formAnswer{"", true}))
		params["inputResponses"] = map[string]any{"fresh_run": map[string]string{"action": "accept"}}
	}
	h.slow = newSlowDelivery()
	assertBoundedDelivery(t, f, h.slow, deliveryCheck{deliveryRequest("tools/call", params), drain})
	assertDecisionNoMutation(t, f)
}

func deliveryRequest(method string, params map[string]any) string {
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	return string(data)
}

type deliveryCheck struct {
	body  string
	drain bool
}

func assertBoundedDelivery(t *testing.T, f *fixture, slow *slowDelivery, check deliveryCheck) {
	t.Helper()
	client, hs := secondHTTP(t, f)
	joined := make(chan struct{})
	hs.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(joined)
		f.server.Handler().ServeHTTP(w, r)
	})
	reply := make(chan string, 1)
	go func() {
		r, err := secondDo(client, "/mcp", check.body)
		if err != nil {
			reply <- err.Error()
			return
		}
		defer func() { _ = r.Body.Close() }()
		data, err := io.ReadAll(r.Body)
		if err != nil {
			reply <- err.Error()
			return
		}
		reply <- string(data)
	}()
	<-slow.started
	if check.drain {
		f.server.BeginDrain()
	}
	<-slow.expired
	synctest.Wait()
	var got string
	select {
	case got = <-reply:
	default:
		t.Error("expired dependency retained caller connection")
	}
	select {
	case <-joined:
		t.Error("handler abandoned unjoined dependency work")
	default:
	}
	close(slow.release)
	<-joined
	if got == "" {
		got = <-reply
	}
	assertDeliveryRefusal(t, got, check.drain)
}

func assertDeliveryRefusal(t *testing.T, got string, drain bool) {
	t.Helper()
	if !json.Valid([]byte(got)) || !strings.Contains(got, `"error"`) && !strings.Contains(got, `"isError":true`) {
		t.Fatal("missing bounded protocol refusal", got)
	}
	if drain && !strings.Contains(got, `"code":-32001`) {
		t.Fatal("drain lost its restart refusal", got)
	}
}
