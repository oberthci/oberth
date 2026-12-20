package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBusyIdentityPollsAndPromotesWithoutRetainedTasks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, checkBusyIdentityPollsAndPromotes)
}

func checkBusyIdentityPollsAndPromotes(t *testing.T) {
	t.Helper()
	f := busyObservationFixture(t)
	c := workerCaller()
	c.CredentialID = "credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(c))
	host := startQuotaPipeServer(t, server.Handler())
	remote := quotaClient(t, host.URL, host.Client().Transport)
	for range 4 {
		run := quotaCall[apicontract.RunRecord](t, remote, "run_get", apicontract.RunGetArgs{ID: runID})
		if run.ID != runID {
			t.Fatal("poll lost run", run)
		}
		page := quotaCall[apicontract.RunPage](t, remote, "run_list", apicontract.RunListArgs{})
		if len(page.Runs) != 1 {
			t.Fatal("poll lost run list", page)
		}
	}
	result := quotaCall[apicontract.PromoteResult](t, remote, "promote", apicontract.PromoteArgs{Repo: repository, SHA: head})
	if result.TestedRunID != runID {
		t.Fatal("busy promotion lost evidence", result)
	}
	// A foreground timeout still returns durable state at a full retention quota.
	status := quotaCall[apicontract.PromotionWaitResult](t, remote, "promote_status", apicontract.PromoteStatusArgs{ID: result.ID, TimeoutS: 1})
	if !status.TimedOut || status.Promotion == nil || status.Promotion.ID != result.ID || status.Promotion.Status != model.PromotionPassed {
		t.Fatal("busy promotion wait lost durable state", status)
	}
	wait := quotaCall[apicontract.WaitResult](t, remote, "commit_wait", apicontract.WaitArgs{Repo: repository, SHA: head})
	if wait.Run == nil || wait.Run.ID != runID || wait.TimedOut {
		t.Fatal("foreground CI wait lost result", wait)
	}
}

func busyObservationFixture(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	db := landedStore(t, f)
	landedRepository(t, db)
	b := batch(t)
	b.Runs[0].Request.Assist = new(false)
	b.Runs[0].Prepared = landedAdmission(t, runID, b.Runs[0].Request)
	if _, err := db.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	useNoticeStore(t, f, db)
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	now := f.c.Now()
	for i := range 1024 {
		row := stateport.ObservationRecord{ID: fmt.Sprintf("retained-%d", i), Owner: caller().Identity, Tool: "run_wait", Status: "cancelled", Revision: 1, Created: now, Updated: now, Deadline: now, Expires: now.Add(time.Hour), State: json.RawMessage(`{}`)}
		if err := db.InsertObservation(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID})
	_, err := f.s.CreateTask(t.Context(), workerCaller(), "run_wait", raw)
	requireCode(t, err, publicerr.Unavailable)
	return f
}

func quotaHTTPClient(t *testing.T, f *fixture, c apicontract.Caller) *client.Client {
	t.Helper()
	c.CredentialID = "credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(c))
	host := httptest.NewTLSServer(server.Handler())
	t.Cleanup(host.Close)
	return quotaClient(t, host.URL, host.Client().Transport)
}

func quotaClient(t *testing.T, address string, transport http.RoundTripper) *client.Client {
	t.Helper()
	remote, err := client.New(client.Config{Wait: func(context.Context, time.Duration) error { t.Fatal("unexpected read retry"); return nil }, Options: client.Options{URL: address}, Transport: reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		r.Header.Set("Authorization", "Bearer valid")
		return transport.RoundTrip(r)
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	return remote
}

// Use an in-memory listener so virtual time can advance with both HTTP ends
// blocked, while the actual TLS, streaming and client transports still run.
func startQuotaPipeServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	host := httptest.NewUnstartedServer(handler)
	if err := host.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	listener := &quotaPipeListener{pending: make(chan net.Conn), closed: make(chan struct{})}
	host.Listener = listener
	host.StartTLS()
	host.Client().Transport.(*http.Transport).DialContext = listener.dial
	t.Cleanup(host.Close)
	return host
}

type quotaPipeListener struct {
	pending chan net.Conn
	closed  chan struct{}
	stop    sync.Once
}

func (l *quotaPipeListener) Accept() (net.Conn, error) {
	select {
	case peer := <-l.pending:
		return peer, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *quotaPipeListener) Close() error {
	l.stop.Do(func() { close(l.closed) })
	return nil
}

func (l *quotaPipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 443}
}

func (l *quotaPipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, peer := net.Pipe()
	err := net.ErrClosed
	select {
	case l.pending <- peer:
		return client, nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-l.closed:
	}
	_ = client.Close()
	_ = peer.Close()
	return nil, err
}

func quotaCall[O any](t *testing.T, remote *client.Client, name string, args any) O {
	t.Helper()
	var out O
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		if d.Name != name {
			continue
		}
		input, _ := json.Marshal(args)
		value, refused, err := remote.Call(t.Context(), d, input)
		if err != nil || refused {
			t.Fatalf("busy identity %s failed: %s %v", name, value, err)
		}
		if err := json.Unmarshal(value, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Fatal("unknown tool", name)
	return out
}

func TestForegroundWaitRejectsTaskContinuation(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	old := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	_, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: old.TaskID})
	requireCode(t, err, publicerr.InvalidInput)
}

func TestPushOnlyEventsRefusal(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	a := caller()
	a.Scope = []string{":push", repository}
	f.store.Actors[a.Fingerprint] = a
	who := workerCaller()
	who.Actor = a
	remote := quotaHTTPClient(t, f, who)
	_, err := remote.ReadEvents(t.Context(), apicontract.EventsWaitArgs{Own: false})
	if err == nil || !strings.Contains(err.Error(), "Use events_wait with own:true and CI fact kinds") {
		t.Fatal("events lost public authority refusal", err)
	}
}
