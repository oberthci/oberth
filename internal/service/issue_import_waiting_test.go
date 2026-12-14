package service_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestReviewWaitingImportBoundary(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			t.Parallel()
			for _, reason := range []string{"", "   ", "line one\nline two", strings.Repeat("x", 41), "line\u2028two"} {
				t.Run(fmt.Sprintf("reason=%q", reason), func(t *testing.T) {
					t.Parallel()
					p := waitingImportFixture(t, real)
					if _, err := importCall(t, p, importArgs(t, importRecord(5))); err != nil {
						t.Fatal(err)
					}
					checkWaitingImportRefused(t, p, real, reason)
				})
			}
		})
	}
}

func waitingImportFixture(t *testing.T, real bool) *peopleFixture {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	return p
}

func checkWaitingImportRefused(t *testing.T, p *peopleFixture, real bool, reason string) {
	t.Helper()
	before := waitingImportSnapshot(t, p, real)
	bad := importRecord(42)
	bad.State, bad.ClosedAt, bad.WorkStatus, bad.WaitingReason = model.IssueOpen, nil, model.IssueWaiting, reason
	for _, dry := range []bool{false, true} {
		for _, direct := range []bool{false, true} {
			args := importArgs(t, importRecord(7), bad)
			args.DryRun = dry
			var err error
			if direct {
				a := admin()
				_, err = p.f.c.People.Issues.ImportIssues(t.Context(), stateport.Action{Actor: a.Identity, Caller: a}, stateport.IssueImport{
					Records: []model.IssueImportRecord{importRecord(7), bad}, FileSHA256: strings.Repeat("a", 64), DryRun: dry,
				})
			} else {
				_, err = importCall(t, p, args)
			}
			if err == nil {
				t.Fatalf("invalid waiting batch accepted: direct=%t dry=%t reason=%q", direct, dry, reason)
			}
			if !strings.Contains(strings.Join(publicerr.Classify(err).Context, " "), "line 3, issue 42") {
				t.Fatal("waiting refusal lost record location", err)
			}
			if waitingImportSnapshot(t, p, real) != before {
				t.Fatal("invalid waiting batch changed authored or audit state")
			}
		}
	}
}

func waitingImportSnapshot(t *testing.T, p *peopleFixture, real bool) string {
	t.Helper()
	page, err := p.f.c.People.Issues.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{State: "all", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for i := range page.Issues {
		page.Issues[i] = page.Issues[i].Content()
	}
	rows := p.f.store.native.Audits()
	var head stateport.AuditHead
	if real {
		rows, head, err = p.state.Audit(t.Context(), 0, 200)
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(struct {
		Issues []model.Issue
		Audit  []model.AuditAction
		Head   stateport.AuditHead
	}{page.Issues, rows, head})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWaitingImportRemainsEditable(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := waitingImportFixture(t, real)
			for i, reason := range []string{"Needs input", strings.Repeat("x", 40), strings.Repeat("é", 40)} {
				row := importRecord(int64(42 + i))
				row.State, row.ClosedAt, row.WorkStatus, row.WaitingReason = model.IssueOpen, nil, model.IssueWaiting, reason
				args := importArgs(t, row)
				args.DryRun = true
				before := waitingImportSnapshot(t, p, real)
				if _, err := importCall(t, p, args); err != nil || waitingImportSnapshot(t, p, real) != before {
					t.Fatal("valid waiting dry run changed state or refused", err)
				}
				args.DryRun = false
				if _, err := importCall(t, p, args); err != nil {
					t.Fatal(err)
				}
				call, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: row.ID, Title: new("renamed")})
				got, err := execute(t.Context(), call, err)
				if err != nil || got.Issue == nil || got.Issue.Title != "renamed" || got.Issue.WaitingReason != reason {
					t.Fatal("accepted waiting import could not be edited", err)
				}
			}
		})
	}
}
