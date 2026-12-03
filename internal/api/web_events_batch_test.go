package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestBrowserEventRequestsBatchBeforeReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t, nil)
		h := f.bindings.EventsWait.Handler.(*fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult])
		for range 3 {
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- request(f, "POST", "/api/events/wait", []byte(`{"after_id":42}`)) }()
			synctest.Wait()
			inputs, _, _ := h.Observed()
			before := len(inputs)
			timer := time.NewTimer(249 * time.Millisecond)
			<-timer.C
			synctest.Wait()
			select {
			case <-done:
				t.Fatal("browser follower bypassed the batch interval")
			default:
			}
			inputs, _, _ = h.Observed()
			if len(inputs) != before {
				t.Fatal("browser batch occupied a service read")
			}
			// An explicit read does not wait behind browser observation.
			assertSuccess(t, request(f, "GET", "/api/runs", nil))
			timer.Reset(time.Millisecond)
			<-timer.C
			synctest.Wait()
			assertSuccess(t, <-done)
			inputs, _, _ = h.Observed()
			if len(inputs) != before+1 || inputs[len(inputs)-1].AfterID == nil || *inputs[len(inputs)-1].AfterID != 42 {
				t.Fatal("batch lost the event cursor", inputs)
			}
		}
	})
}

func TestBrowserBatchCancellationReleasesCapacity(t *testing.T) {
	for _, drain := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := setup(t, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				r := httptest.NewRequest("POST", "/api/events/wait", strings.NewReader(`{"after_id":42}`)).WithContext(ctx)
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Authorization", "Bearer valid")
				f.server.Handler().ServeHTTP(httptest.NewRecorder(), modernRequest(r))
			}()
			synctest.Wait()
			if drain {
				f.server.BeginDrain()
			} else {
				cancel()
			}
			synctest.Wait()
			select {
			case <-done:
			default:
				t.Fatal("cancelled browser batch retained capacity")
			}
			h := f.bindings.EventsWait.Handler.(*fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult])
			inputs, _, _ := h.Observed()
			if len(inputs) != 0 {
				t.Fatal("cancelled browser batch reached service preparation")
			}
			if !drain {
				assertSuccess(t, request(f, "POST", "/api/events/wait", []byte(`{"after_id":42}`)))
			}
		})
	}
}
