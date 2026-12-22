package model

import "testing"

func TestIssuePriority(t *testing.T) {
	for _, p := range []IssuePriority{"", IssueHigh, IssueMedium, IssueLow} {
		issue, err := (Issue{Priority: p}).NormalizeWorkspace()
		if err != nil || issue.Priority != p.Default() {
			t.Fatalf("default %q: %+v %v", p, issue, err)
		}
		for _, next := range []IssuePriority{IssueHigh, IssueMedium, IssueLow} {
			patch := IssuePatch{Priority: &next}
			got, err := patch.ApplyWorkspace(issue)
			if err != nil || got.Priority != next {
				t.Fatalf("patch %q: %+v %v", next, got, err)
			}
			clone := patch.Clone()
			*clone.Priority = "invalid"
			if *patch.Priority != next {
				t.Fatal("patch clone shares priority")
			}
		}
		kept, err := (IssuePatch{}).ApplyWorkspace(issue)
		if err != nil || kept.Priority != issue.Priority {
			t.Fatal("omission changed priority", kept, err)
		}
	}
}

func TestIssuePriorityInvalid(t *testing.T) {
	for _, p := range []IssuePriority{"", "urgent", "HIGH", "high,low"} {
		if err := (IssuePatch{ID: 1, Priority: &p}).Validate(); err == nil {
			t.Fatalf("accepted patch %q", p)
		}
	}
	if _, err := (Issue{Priority: "urgent"}).NormalizeWorkspace(); err == nil {
		t.Fatal("accepted invalid create")
	}
}

func TestIssuePriorityFilter(t *testing.T) {
	for _, value := range []string{"", "high", "medium", "low", "high,medium", "high,medium,low"} {
		f := IssueFilter{Priority: value}
		if err := f.ValidatePriority(); err != nil {
			t.Fatal(value, err)
		}
		for _, p := range []IssuePriority{IssueHigh, IssueMedium, IssueLow} {
			want := value == "" || value == string(p) || value == "high,medium,low" || value == "high,medium" && p != IssueLow
			if f.IncludesPriority(p) != want {
				t.Fatal(value, p)
			}
		}
	}
	for _, value := range []string{"urgent", "HIGH", "high,", ",medium", "all"} {
		if (IssueFilter{Priority: value}).ValidatePriority() == nil {
			t.Fatal("accepted", value)
		}
	}
}

func TestIssuePriorityCounts(t *testing.T) {
	var counts IssueCounts
	for _, p := range []IssuePriority{IssueHigh, IssueMedium, IssueLow} {
		counts.CountPriority("backlog", p, 1)
		counts.CountPriority("closed", p, 2)
	}
	counts.Add(counts)
	if counts.High != 2 || counts.Medium != 2 || counts.Low != 2 {
		t.Fatal(counts)
	}
}

func TestIssueBacklogPriorityFilter(t *testing.T) {
	for _, value := range []string{"backlog", "high,backlog", "backlog,low"} {
		f := IssueFilter{Priority: value}
		if err := f.ValidatePriority(); err != nil {
			t.Fatal(value, err)
		}
		if !f.IncludesPriority(IssueBacklog) || f.IncludesPriority(IssueMedium) {
			t.Fatal("priority selection changed", value)
		}
	}
	for _, value := range []string{"backlog,", "backlog,urgent", "none,backlog", "BACKLOG"} {
		if (IssueFilter{Priority: value}).ValidatePriority() == nil {
			t.Fatal("accepted invalid filter", value)
		}
	}
}

func TestIssuePriorityCIPreservesChoice(t *testing.T) {
	for _, p := range []IssuePriority{IssueHigh, IssueMedium, IssueLow} {
		issue := Issue{Priority: p}
		for _, passed := range []bool{false, true} {
			issue = issue.WithCIOutcome(CIIssueOutcome{Repo: "origin/team/repo", Passed: passed})
			if issue.Priority != p {
				t.Fatal("CI reset priority", issue)
			}
		}
	}
	if got := (Issue{}).WithCIOutcome(CIIssueOutcome{}); got.Priority != IssueMedium {
		t.Fatal(got)
	}
	if got := (IssueImportRecord{}).Issue(IssueImportSource{}); got.Priority != IssueMedium {
		t.Fatal(got)
	}
}
