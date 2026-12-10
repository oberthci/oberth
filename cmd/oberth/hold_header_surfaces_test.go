package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// Every list producer must preserve the live sibling selected for run_get.
func checkReleasedSiblingRunLists(t *testing.T, f *heldStatusFixture, live model.LiveHold, cursor int64) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprint("cli-list-detail/held=", held), func(t *testing.T) {
			words := []string{"run", "list", "--detail"}
			if held {
				words = append(words, "--held")
			}
			out, diagnostic, code := runAgreementCLI(t, f, words)
			if code != 0 || !strings.Contains(out, "held · "+live.Step) || strings.Contains(out, "held · build") {
				t.Fatalf("list detail lost live header: code=%d diagnostic=%s\n%s", code, diagnostic, out)
			}
		})
		t.Run(fmt.Sprint("mcp-list/held=", held), func(t *testing.T) {
			raw := heldStatusTool(t, server, "run_list", apicontract.RunListArgs{Held: held})
			checkReleasedSiblingRunPage(t, raw, live)
		})
		t.Run(fmt.Sprint("web-list/held=", held), func(t *testing.T) {
			raw := siblingWebRead(t, server, fmt.Sprint("/api/runs?held=", held), "")
			checkReleasedSiblingRunPage(t, raw, live)
		})
	}
	t.Run("web-event-refresh", func(t *testing.T) {
		// Events invalidate the view; they do not carry RunRecords. Follow a
		// durable event with the same current-state reads as the browser.
		body := fmt.Sprintf(`{"after_id":%d,"snapshot":true,"run_ids":[%q]}`, cursor, f.run.ID)
		raw := siblingWebRead(t, server, "/api/events/wait", body)
		var events apicontract.EventResult
		if err := json.Unmarshal(raw, &events); err != nil || len(events.Events) == 0 || events.NextAfterID <= cursor {
			t.Fatal("missing refresh event", string(raw), err)
		}
		checkReleasedSiblingRunPage(t, siblingWebRead(t, server, "/api/runs", ""), live)
		checkReleasedSiblingView(t, siblingWebRead(t, server, "/api/runs/"+f.run.ID+"?view=dashboard", ""), live)
	})
}

func releasedSiblingEventCursor(t *testing.T, server *api.Server, id string) int64 {
	t.Helper()
	raw := heldStatusTool(t, server, "events_wait", apicontract.EventsWaitArgs{Snapshot: true, RunIDs: []string{id}})
	var events apicontract.EventResult
	if err := json.Unmarshal(raw, &events); err != nil {
		t.Fatal(err)
	}
	return events.NextAfterID
}

func siblingWebRead(t *testing.T, server *api.Server, path, body string) []byte {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer valid")
	request.Header.Set("Content-Type", "application/json")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	return reply.Body.Bytes()
}

func checkReleasedSiblingRunPage(t *testing.T, raw []byte, live model.LiveHold) {
	t.Helper()
	var page apicontract.RunPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal("run list lost fixture", string(raw), err)
	}
	i := slices.IndexFunc(page.Runs, func(run apicontract.RunRecord) bool { return run.ID == live.RunID })
	if i < 0 {
		t.Fatal("run list lost fixture", string(raw))
	}
	run := page.Runs[i]
	if run.ID != live.RunID || run.DisplayReason != "held for debugging" || run.AssistanceHeader != (model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: live.Step}) {
		t.Error("run list lost live sibling header", string(raw))
	}
	if run.AssistanceExclusion != (model.AssistanceExclusion{}) {
		t.Error("run list gained detail-only frozen evidence", string(raw))
	}
	checkHoldListReason(t, run.DisplayReason)
}
