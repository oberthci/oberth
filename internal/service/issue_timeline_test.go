package service_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueTimelineWire(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "January", Kind: "milestone", Due: new("2025-01-31"), Upstream: "origin"})
			var weeks []int64
			for i := range 5 {
				child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: fmt.Sprintf("Week %d", i+1), Kind: "milestone", Due: new(fmt.Sprintf("2025-01-%02d", 3+i*7)), Upstream: "origin", Milestones: []int64{root.ID}})
				weeks = append(weeks, child.ID)
			}
			for i, label := range []string{"own:zoe", "own:amy", "own:bea", "other", "own:amy"} {
				createWorkspace(t, p, apicontract.IssueCreateArgs{Title: fmt.Sprintf("Task %d", i), Upstream: "origin", Labels: []string{label}, Milestones: []int64{weeks[i], root.ID}})
			}
			registerIssueUpstream(t, p, "private")
			hidden := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "hidden plan", Kind: "milestone", Due: new("2025-01-02"), Upstream: "private"})
			who := workerCaller()
			who.CredentialID = "test-credential"
			server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
			path := func(id int64) string { return fmt.Sprintf("/api/issues/%d/timeline", id) }
			var web, tool apicontract.IssueTimeline
			readListWire(t, server, path(root.ID), &web)
			raw := scopeMCPBody(t, scopedMCPRequest(server, "issue_timeline", fmt.Sprintf(`{"id":%d}`, root.ID)))
			if err := json.Unmarshal([]byte(raw), &tool); err != nil || !reflect.DeepEqual(web, tool) || strings.Contains(raw, "description") || strings.Contains(raw, "hidden") {
				t.Fatal(err, web, raw)
			}
			checkTimelineSchedule(t, web)
			checkTimelineBars(t, web, weeks)
			if w := scopedHTTPRequest(server, "GET", path(web.Lanes[0].Issues[0].ID), ""); w.Code != 400 {
				t.Fatal(w.Code, w.Body.String())
			}
			if w := scopedHTTPRequest(server, "GET", path(hidden.ID), ""); w.Code != 404 {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

func checkTimelineSchedule(t *testing.T, web apicontract.IssueTimeline) {
	t.Helper()
	if len(web.Bands) != 5 || web.Parent.Start != "2024-12-28" || web.Bands[1].Start != "2025-01-04" || web.Bands[4].Due != web.Parent.Due || len(web.Lanes) != 4 {
		t.Fatal("wrong schedule", web)
	}
	for i, owner := range []string{"amy", "bea", "zoe", ""} {
		if web.Lanes[i].Owner != owner {
			t.Fatal("owner assignment", web)
		}
	}
}

func checkTimelineBars(t *testing.T, web apicontract.IssueTimeline, weeks []int64) {
	t.Helper()
	bars := web.Lanes[0].Issues
	if len(bars) != 2 || bars[0].Milestone != weeks[1] || bars[1].Milestone != weeks[4] || bars[0].State != "open" || bars[0].Overdue != (web.Today > "2025-01-10") {
		t.Fatal("wrong bars", bars)
	}
}
