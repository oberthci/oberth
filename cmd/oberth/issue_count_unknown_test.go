package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestReviewCLIUnknownMergedCount(t *testing.T) {
	for _, tc := range []struct {
		name       string
		counts     model.IssueCounts
		empty      bool
		header     string
		mergedJSON string
	}{
		{"unknown with issue", model.IssueCounts{Medium: 1, Open: 1, Backlog: 1, DeliveryIncomplete: true}, false,
			"1 open (0 working, 0 review, 0 blocked, 0 idle, merged unknown, 1 backlog), 0 closed; 0 high; 1 medium; 0 low", "null"},
		{"unknown empty", model.IssueCounts{DeliveryIncomplete: true}, true,
			"0 open (0 working, 0 review, 0 blocked, 0 idle, merged unknown, 0 backlog), 0 closed; 0 high; 0 medium; 0 low", "null"},
		{"omitted zero", model.IssueCounts{Medium: 1, Open: 1, Backlog: 1}, false,
			"1 open (0 working, 0 review, 0 blocked, 0 idle, 0 merged, 1 backlog), 0 closed; 0 high; 1 medium; 0 low", ""},
		{"known count", model.IssueCounts{Medium: 1, Open: 1, Merged: 1}, false,
			"1 open (0 working, 0 review, 0 blocked, 0 idle, 1 merged, 0 backlog), 0 closed; 0 high; 1 medium; 0 low", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := apicontract.IssuePage{Counts: tc.counts, DeliveryIncomplete: tc.counts.DeliveryIncomplete, Issues: []model.Issue{}}
			if !tc.empty {
				view, delivery := "backlog", "none"
				if tc.counts.Merged != 0 {
					view, delivery = "merged", "merged"
				}
				if tc.counts.DeliveryIncomplete {
					delivery = "unknown"
				}
				page.Total = 1
				page.Issues = append(page.Issues, model.Issue{Priority: model.IssueMedium, ID: 1, State: model.IssueOpen, View: view, Delivery: delivery, Title: "count fixture"})
			}
			b := fake.Bindings()
			b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
			app, out, diag := fixture(t, b)
			if code := app.run(t.Context(), []string{"issue", "list"}); code != 0 {
				t.Fatal(code, diag.String())
			}
			if header := strings.Split(out.String(), "\n")[0]; header != tc.header {
				t.Fatalf("merged count lost wire meaning: got %q want %q", header, tc.header)
			}
			checkCLIMergedJSON(t, b, tc.mergedJSON)
		})
	}
}

func checkCLIMergedJSON(t *testing.T, b apicontract.Bindings, want string) {
	t.Helper()
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"issue", "list", "--json"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	var page struct{ Counts map[string]json.RawMessage }
	if err := json.Unmarshal(out.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	got, present := page.Counts["merged"]
	if present != (want != "") || string(got) != want {
		t.Fatalf("merged machine value changed: present=%t got=%s want=%q", present, got, want)
	}
}
