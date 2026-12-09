package main

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestConcurrentRunSizingReachesTransportAndObservationStore(t *testing.T) {
	t.Parallel()
	c := testComposition(t)
	c.api.BeginDrain()
	c.settings.SourceDelivery = &runtimeconfig.Capacity{ConcurrentRuns: 30}
	c.config.DatabaseFile = t.TempDir() + "/state.db"
	parts, err := openStorage(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := newLifecycle(t.Context(), parts).stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	checkComposedTaskBudget(t, c)
	checkComposedWaitBudget(t, c)
}

func checkComposedTaskBudget(t *testing.T, c *composition) {
	t.Helper()
	now := c.clock.Now()
	for i := range 224 {
		err := c.store.InsertObservation(t.Context(), stateport.ObservationRecord{ID: fmt.Sprint(i), Owner: fmt.Sprint(i / 64), Status: "working", Revision: 1, Created: now, Updated: now, Deadline: now.Add(time.Hour), Expires: now.Add(25 * time.Hour)})
		if err != nil {
			t.Fatal("configured Task capacity did not reach storage", i, err)
		}
	}
	err := c.store.InsertObservation(t.Context(), stateport.ObservationRecord{ID: "overflow", Owner: "overflow", Status: "working", Revision: 1, Deadline: now.Add(time.Hour), Expires: now.Add(25 * time.Hour)})
	if err != nil {
		t.Fatal("live Tasks acquired a global ceiling", err)
	}
}

func checkComposedWaitBudget(t *testing.T, c *composition) {
	t.Helper()
	started := make(chan struct{}, 281)
	c.bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Run: func(ctx context.Context) (apicontract.EventResult, error) {
		started <- struct{}{}
		<-ctx.Done()
		return apicontract.EventResult{}, ctx.Err()
	}}
	if err := newTransport(t.Context(), c, io.Discard); err != nil {
		t.Fatal(err)
	}
	defer c.api.BeginDrain()
	ctx, cancel := context.WithCancel(t.Context())
	var joined sync.WaitGroup
	defer func() { cancel(); joined.Wait() }()
	auth := c.auth.(*fake.Authenticator)
	for i := range 280 {
		identity := fmt.Sprint(i / 64)
		if i >= 276 {
			identity = "overflow"
		}
		auth.Set(apicontract.Caller{Actor: actor.Actor{Identity: identity, Fingerprint: identity, Admin: true}, CredentialID: fmt.Sprint(i)}, nil)
		r := httptest.NewRequest("POST", "/api/events/wait", strings.NewReader("{}")).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer valid")
		done := make(chan struct{})
		joined.Go(func() { defer close(done); c.api.Handler().ServeHTTP(httptest.NewRecorder(), r) })
		select {
		case <-started:
		case <-done:
			t.Fatal("configured wait capacity did not reach transport", i)
		}
	}
	auth.Set(apicontract.Caller{Actor: actor.Actor{Identity: "overflow", Admin: true}, CredentialID: "overflow"}, nil)
	r := httptest.NewRequest("POST", "/api/events/wait", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	joined.Go(func() { defer close(done); c.api.Handler().ServeHTTP(w, r) })
	select {
	case <-started:
		t.Fatal("transport admitted fifth connection beyond full shared pool")
	case <-done:
	}
	if !strings.Contains(w.Body.String(), "Server wait limit reached.") {
		t.Fatal("configured transport ceiling missing", w.Body.String())
	}
}

func TestObservationStartupRejectsInvalidSizing(t *testing.T) {
	for _, storage := range []bool{false, true} {
		c := testComposition(t)
		c.api.BeginDrain()
		c.settings.SourceDelivery = &runtimeconfig.Capacity{ConcurrentRuns: 101}
		c.config.DatabaseFile = t.TempDir() + "/state.db"
		var err error
		if storage {
			_, err = openStorage(t.Context(), c)
		} else {
			err = newTransport(t.Context(), c, io.Discard)
		}
		if err == nil {
			t.Fatal("invalid sizing reached an observation owner", storage)
		}
	}
}
