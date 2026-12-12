package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestTrimRunAccountingAndTimingRequireDetail(t *testing.T) {
	raw := trimRunPayload()
	app, out, _ := fixture(t, fake.Bindings())
	for _, detail := range []bool{false, true} {
		out.Reset()
		if err := app.render(raw, false, commonOptions{detail: detail}); err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"physical", "123", "Native timing caveat", "queued observed"} {
			if strings.Contains(out.String(), text) != detail {
				t.Fatalf("detail=%v %q: %s", detail, text, out.String())
			}
		}
		if !strings.Contains(out.String(), "oberth log run build") {
			t.Fatal(out.String())
		}
	}

	out.Reset()
	if err := app.render(raw, false, commonOptions{json: true}); err != nil || strings.TrimSpace(out.String()) != string(raw) {
		t.Fatal("raw facts changed", out.String(), err)
	}
}

func trimRunPayload() json.RawMessage {
	return json.RawMessage(`{"id":"run","status":"failed","ref":"topic","log_usage":{"physical_run_id":"physical","body":{"logical":123}},"detail":"Native timing caveat","failure":{"failed_step":"build"},"steps":[{"name":"build","status":"failed","detail":"queued observed: unknown"}]}`)
}

func TestTrimMCPRunViews(t *testing.T) {
	raw := trimRunPayload()
	for _, tool := range []string{"run_get", "run_wait", "commit_wait"} {
		data := raw
		if tool != "run_get" {
			data = append(append([]byte(`{"run":`), raw...), []byte(`,"timed_out":false}`)...)
		}
		text, ok := Display(tool, data)
		if !ok || strings.Contains(text, "physical") || strings.Contains(text, "Native timing") || strings.Contains(text, "queued observed") || !strings.Contains(text, "oberth log run build") {
			t.Fatal(tool, text)
		}
	}
}

func TestTrimIssueListTableAndDetail(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	page := apicontract.IssuePage{Counts: model.IssueCounts{Open: 5}, Total: 6, Issues: []model.Issue{
		{ID: 1, State: model.IssueOpen, WorkStatus: model.IssueWorkStatus(""), Title: "long\n" + strings.Repeat("title ", 25), Body: "body-SENTINEL", UpdatedAt: at},
		{ID: 2, State: model.IssueOpen, WorkStatus: model.IssueWorkStatus(""), Title: "working", Lock: &model.IssueLock{Owner: "owner", Agent: "agent", Host: "host"}, UpdatedAt: at},
		{ID: 3, State: model.IssueOpen, WorkStatus: model.IssueReview, Delivery: "merged", Title: "delivered", UpdatedAt: at},
		{ID: 4, State: model.IssueClosed, WorkStatus: model.IssueWorkStatus(""), Title: "closed", UpdatedAt: at},
		{ID: 5, State: model.IssueOpen, WorkStatus: model.IssueWaiting, Title: "blocked", UpdatedAt: at},
		{ID: 6, State: model.IssueOpen, WorkStatus: model.IssueReview, Delivery: "released", Title: "released", LastWorker: &model.IssueLock{Owner: "previous"}, UpdatedAt: at},
	}}
	for i := range page.Issues {
		page.Issues[i].View = []string{"backlog", "working", "merged", "closed", "blocked", "merged"}[i]
	}
	b := fake.Bindings()
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 || strings.Join(strings.Fields(lines[2]), " ") != "ID VIEW HOLDER UPDATED TITLE" {
		t.Fatal(out.String())
	}
	assertTrimIssueRows(t, lines)
	if strings.Contains(out.String(), "body-SENTINEL") {
		t.Fatal(out.String())
	}

	raw, _ := json.Marshal(page)
	if block, ok := Display("issue_list", raw); ok {
		t.Fatal("issue list must keep its released machine envelope", block)
	}
	out.Reset()
	if code := app.run(t.Context(), []string{"issue", "list", "--detail"}); code != 0 || !strings.Contains(out.String(), "body-SENTINEL") || !strings.Contains(out.String(), "issues[1] / lock / owner: owner") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func assertTrimIssueRows(t *testing.T, lines []string) {
	t.Helper()
	for i, want := range []string{"1 backlog -", "2 working agent@host", "3 merged -", "4 closed -", "5 blocked -", "6 merged was previous"} {
		row := strings.Join(strings.Fields(lines[i+3]), " ")
		if !strings.HasPrefix(row, want) || !strings.Contains(row, "2026-12-10T12:00:00Z") {
			t.Fatal(want, row)
		}
	}
	if !strings.HasSuffix(lines[3], strings.TrimSpace("long "+strings.Repeat("title ", 25))) {
		t.Fatal(lines)
	}
}

func TestTrimIssueListEmptyDetailOnce(t *testing.T) {
	b := fake.Bindings()
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: apicontract.IssuePage{Issues: []model.Issue{}}}
	app, out, diag := fixture(t, b)
	for _, args := range [][]string{{"issue", "list"}, {"issue", "list", "--detail"}} {
		out.Reset()
		if code := app.run(t.Context(), args); code != 0 || strings.Count(out.String(), "no issues") != 1 {
			t.Fatal(code, out.String(), diag.String())
		}
	}
}
