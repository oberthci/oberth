package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueListDefaultsToFiftyWithContinuation(t *testing.T) {
	t.Parallel()
	p := people(t)
	first := createTask(t, p, "origin", "first task")
	for range 50 {
		createTask(t, p, "origin", "another task")
	}
	call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{})
	page, err := execute(t.Context(), call, err)
	if err != nil || len(page.Issues) != 50 {
		t.Fatal("default page must contain fifty issues", len(page.Issues), err)
	}
	if page.NextBefore != page.Issues[49].ID || page.NextBefore == 0 {
		t.Fatal("default page lost its continuation", page.NextBefore)
	}
	call, err = p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{Before: page.NextBefore})
	last, err := execute(t.Context(), call, err)
	if err != nil || len(last.Issues) != 1 || last.Issues[0].ID != first.ID || last.NextBefore != 0 {
		t.Fatal("continuation did not return the remaining issue", last, err)
	}
}
