package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
)

func TestExpiredExecSaysItsResultIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		expired, release := make(chan struct{}), make(chan struct{})
		s := secondDeadlineToolServer(t, "run_hold_exec", true, deadlineSignals{expired, release})
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run_hold_exec","arguments":{}}}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer test")
		w := &secondDeadlineWriter{ResponseRecorder: httptest.NewRecorder(), flushed: make(chan struct{})}
		done := make(chan struct{})
		go func() { defer close(done); s.Handler().ServeHTTP(w, modernRequest(r)) }()
		<-expired
		synctest.Wait()
		reply := w.Body.String()
		close(release)
		<-done
		t.Logf("expired exec reply: %s", reply)
		for _, want := range []string{`"isError":true`, "may have completed", "exec result is lost", "cannot be read later", "never replay"} {
			if !strings.Contains(reply, want) {
				t.Errorf("expired exec omitted %q: %s", want, reply)
			}
		}
		if strings.Contains(reply, "late-success") || w.Body.String() != reply {
			t.Fatal("late exec rewrote the expired reply", w.Body.String())
		}
	})
}
