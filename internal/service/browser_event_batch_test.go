package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestBrowserEventBatchRetainsCommittedEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := realEventsFixture(t)
		before, err := f.c.Events.Events(t.Context(), stateport.EventFilter{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		who := workerCaller()
		who.CredentialID = "test-credential"
		server := serviceHTTPServer(t, f, apifake.NewAuth(who))
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			r := httptest.NewRequest("POST", "/api/events/wait", strings.NewReader(fmt.Sprintf(`{"after_id":%d}`, before.LatestID)))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer valid")
			w := httptest.NewRecorder()
			server.Handler().ServeHTTP(w, r)
			done <- w
		}()
		synctest.Wait()
		first := acceptLiveRun(t, f, "refs/heads/first")
		timer := time.NewTimer(249 * time.Millisecond)
		<-timer.C
		last := acceptLiveRun(t, f, "refs/heads/last")
		timer.Reset(time.Millisecond)
		<-timer.C
		synctest.Wait()
		var response *httptest.ResponseRecorder
		select {
		case response = <-done:
		default:
			t.Fatal("browser batch did not deliver the committed burst")
		}
		var page apicontract.EventResult
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || response.Code != 200 {
			t.Fatal("browser batch failed", response.Body.String(), err)
		}
		if page.Gap || len(page.Events) != 2 || page.Events[0].RunID != first.ID || page.Events[1].RunID != last.ID || page.NextAfterID != page.Events[1].ID {
			t.Fatal("browser batch lost committed events or their cursor", page)
		}
	})
}

func TestReviewBrowserFirstSubscriptionRetainsInFlightCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := realEventsFixture(t)
		who := workerCaller()
		who.CredentialID = "test-credential"
		server := serviceHTTPServer(t, f, apifake.NewAuth(who))
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			r := httptest.NewRequest("POST", "/api/events/wait", strings.NewReader(`{"timeout_s":1}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer valid")
			w := httptest.NewRecorder()
			server.Handler().ServeHTTP(w, r)
			done <- w
		}()
		synctest.Wait()
		timer := time.NewTimer(100 * time.Millisecond)
		<-timer.C
		committed := acceptLiveRun(t, f, "refs/heads/first-subscription")
		response := <-done
		var page apicontract.EventResult
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || response.Code != 200 {
			t.Fatal("browser request failed", response.Body.String(), err)
		}
		if len(page.Events) != 1 || page.Events[0].RunID != committed.ID {
			t.Fatalf("in-flight commit skipped: timed_out=%v events=%v cursor=%d latest=%d", page.TimedOut, page.Events, page.NextAfterID, page.LatestID)
		}
	})
}
