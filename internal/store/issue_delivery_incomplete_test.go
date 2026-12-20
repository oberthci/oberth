package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestDeliveryPromotionNamesBadFields(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	for _, value := range []string{
		`{}`,
		`{"source_ref":"main","target_ref":"release","result_sha":"r","base_sha":"b","source_sha":"s","batch_uncertain":"invalid"}`,
	} {
		tx, err := s.writer.BeginTx(t.Context(), nil)
		requireOK(t, err)
		_, err = tx.ExecContext(t.Context(), `INSERT INTO promotions(id,repo_id,revision,status,caller,value) VALUES('broken',?,1,'passed','{}',?)`, repo.ID, value)
		requireOK(t, err)
		_, err = deliveryPromotions(t.Context(), tx, []string{repo.Canonical}, nil)
		requireOK(t, tx.Rollback())
		requireRecordFormat(t, err, promotionRecord)
	}
}

func TestIssueDeliveryIncompleteIsExplicit(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	_, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "repair", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO promotions(id,repo_id,revision,status,caller,value) VALUES('broken',?,1,'passed','{}','not-json')`, repo.ID)
	requireOK(t, err)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	f := model.IssueFilter{State: "open", Limit: 20, Workspace: true}
	page, err := s.ScopedIssues(t.Context(), scope, f)
	requireOK(t, err)
	if !page.DeliveryIncomplete || page.Finished != nil || page.Total != 1 || !page.Workspace.Counts.DeliveryIncomplete {
		t.Fatal(page)
	}
	raw, err := json.Marshal(page.Counts)
	requireOK(t, err)
	if !strings.Contains(string(raw), `"merged":null`) || !strings.Contains(string(raw), `"released":null`) {
		t.Fatal(string(raw))
	}
	for _, status := range []model.IssueWorkStatus{"merged", "released"} {
		f.WorkStatus = status
		_, err = s.ScopedIssues(t.Context(), scope, f)
		problem := publicerr.Classify(err)
		if err == nil || problem.Reason() != "delivery evidence incomplete" || publicerr.CheckMessage(problem.Reason(), 40) != nil || !strings.Contains(problem.Detail, "Next: issue_list") {
			t.Fatal(err)
		}
	}
}
