package sourcedelivery_test

import (
	"context"
	"k8s.io/utils/clock"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestEveryLoadHasOneFinalSummaryIncludingSuccessAndCapacity(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
		phase  sourcedelivery.Phase
	}{
		{"ok", 200, sourcedelivery.Auth},
		{"forbidden", 403, sourcedelivery.Auth},
		{"unavailable", 503, sourcedelivery.Export},
		{"unavailable", 503, sourcedelivery.Archive},
	} {
		t.Run(tc.code+tc.phase.String(), func(t *testing.T) {
			cfg := deliveryRulesConfig()
			var summaries []sourcedelivery.Summary
			cfg.Metric = func(s sourcedelivery.Summary) { summaries = append(summaries, s) }
			if tc.code == "forbidden" {
				cfg.Authenticate = func(context.Context, string) (sourcedelivery.Caller, error) {
					return sourcedelivery.Caller{}, &sourcedelivery.Failure{Code: tc.code}
				}
			}
			if tc.status == 503 {
				cfg.Stage = func(ctx context.Context, _ sourcecontract.Binding) (sourcedelivery.Staged, error) {
					defer sourcedelivery.Measure(ctx, tc.phase, true)()
					return sourcedelivery.Staged{}, &sourcedelivery.Failure{Code: "unavailable", Reason: "export-slot"}
				}
			}
			response := requestRulesSource(t, sourcedelivery.New(cfg), sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
			if response.Code != tc.status || len(summaries) != 1 || summaries[0].Code != tc.code {
				t.Fatalf("response %d summaries %+v", response.Code, summaries)
			}
			if tc.status == http.StatusServiceUnavailable && (response.Body.String() != "{\"version\":1,\"code\":\"unavailable\"}\n" || response.Header().Get("Retry-After") != "1") {
				t.Fatal("wire changed", response)
			}
		})
	}
}

func TestMeasuredDelayUsesSeparateWaitAndService(t *testing.T) {
	ctx, o := sourcedelivery.Observe(t.Context(), "load")
	start := (clock.RealClock{}).Now()
	end := sourcedelivery.Measure(ctx, sourcedelivery.Archive, true)
	(clock.RealClock{}).Sleep(20 * time.Millisecond)
	end()
	actual := (clock.RealClock{}).Since(start)
	s := o.Finish("unavailable", context.DeadlineExceeded)
	if !s.Blocked || !s.Cancelled || s.Phase != sourcedelivery.Archive || s.Service[sourcedelivery.Archive] != 0 || s.Wait[sourcedelivery.Archive] < actual*95/100 || s.Wait[sourcedelivery.Archive] > actual*105/100 {
		t.Fatalf("lost measured wait: %+v actual=%s", s, actual)
	}
}

func TestAuthorizationCapsHaveDistinctCausesAndIdenticalRetryResponses(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		auth         int
	}{{"global", "auth-cap", 2}, {"workflow", "workflow-auth-cap", 3}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := deliveryRulesConfig()
			cfg.Budgets.Auth = tc.auth
			summaries := make(chan sourcedelivery.Summary, 3)
			cfg.Metric = func(s sourcedelivery.Summary) { summaries <- s }
			server := holdSourceAuthorizationReads(t, cfg)
			descriptor := sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}
			response := requestRulesSource(t, server, descriptor)
			if response.Code != 503 || response.Header().Get("Retry-After") != "1" || response.Body.String() != "{\"version\":1,\"code\":\"unavailable\"}\n" {
				t.Fatal("capacity retry contract changed", response)
			}
			s := <-summaries
			if s.Reason != tc.reason || s.Code != "unavailable" || !s.Blocked || s.Phase != sourcedelivery.Auth {
				t.Fatalf("authorization cap misidentified: %+v", s)
			}
		})
	}
}

func holdSourceAuthorizationReads(t *testing.T, cfg sourcedelivery.Config) *sourcedelivery.Server {
	t.Helper()
	entered, release := make(chan struct{}, 2), make(chan struct{})
	cfg.Run = func(ctx context.Context, _ string) (sourcedelivery.Run, error) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return sourcedelivery.Run{}, &sourcedelivery.Failure{Code: "forbidden"}
	}
	server := sourcedelivery.New(cfg)
	var workers sync.WaitGroup
	t.Cleanup(func() { close(release); workers.Wait() })
	for range 2 {
		workers.Go(func() {
			requestRulesSource(t, server, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
		})
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("authorizations did not reach the blocking run read")
		}
	}
	return server
}
