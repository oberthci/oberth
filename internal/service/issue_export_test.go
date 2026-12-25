package service_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueExportImportWorkspace(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			checkExportWorkspace(t, issueUpstreamPeople(t, real))
		})
	}
}

func checkExportWorkspace(t *testing.T, p *peopleFixture) {
	t.Helper()
	root, child := importRecord(21), importRecord(96)
	root.Kind, root.Due = model.IssueMilestone, "2027-01-30"
	child.Priority, child.Labels, child.Milestones = model.IssueHigh, []string{"blue"}, []int64{21}
	file := importArgs(t, child, root)
	bad := file
	bad.JSONL = strings.Replace(bad.JSONL, "[21]", "[97]", 1)
	if _, err := importCall(t, p, bad); err == nil {
		t.Fatal("missing parent accepted")
	}
	file.DryRun = true
	if _, err := importCall(t, p, file); err != nil {
		t.Fatal(err)
	}
	file.DryRun = false
	if _, err := importCall(t, p, file); err != nil {
		t.Fatal(err)
	}
	checkImportedWorkspaceMetadata(t, p)
	if r, err := importCall(t, p, file); err != nil || !r.AlreadyImported {
		t.Fatal("replay", r, err)
	}
	file.JSONL = strings.Replace(file.JSONL, "blue", "green", 1)
	if _, err := importCall(t, p, file); err == nil {
		t.Fatal("labels excluded from replay identity")
	}
}

func checkImportedWorkspaceMetadata(t *testing.T, p *peopleFixture) {
	t.Helper()
	for _, id := range []int64{21, 96} {
		get, err := p.f.s.PrepareIssueGet(t.Context(), adminCaller(), apicontract.IssueGetArgs{ID: id})
		issue, err := execute(t.Context(), get, err)
		if err != nil {
			t.Fatal(err)
		}
		if id == 21 && (issue.Kind != model.IssueMilestone || issue.Due != "2027-01-30") {
			t.Fatal("milestone lost")
		}
		if id == 96 && (issue.Priority != model.IssueHigh || !slices.Equal(issue.Milestones, []int64{21}) || !slices.Equal(issue.Labels, []string{"blue"})) {
			t.Fatal("membership or labels lost")
		}
	}
}
