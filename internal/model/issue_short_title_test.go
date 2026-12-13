package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIssueShortTitleCharactersAndText(t *testing.T) {
	for _, value := range []string{"", "x", strings.Repeat("界", 60), strings.Repeat("🙂", 60), "Invented <name> & value", "e\u0301", "名\u200d称"} {
		if err := ValidateIssueShortTitle(value); err != nil {
			t.Fatalf("valid value refused: %v", err)
		}
	}
	for _, value := range []string{strings.Repeat("界", 61), "\x00", "\t", "one\ntwo", "one\rtwo", "\u0085", "\u2028", "\u2029", "  ", "\u200b", " \u200d\u2060\ufeff ", "\u0301\ufe0f", "\u115f\u1160\u3164\uffa0\u2800", string([]byte{0xff})} {
		if err := ValidateIssueShortTitle(value); err == nil {
			t.Fatal("invalid text accepted")
		}
	}
	err := ValidateIssueShortTitle(strings.Repeat("界", 61))
	if !strings.Contains(err.Error(), "60") || !strings.Contains(err.Error(), "61") {
		t.Fatal("refusal misses limit/count", err)
	}
}

func TestIssueShortTitleContentAndCI(t *testing.T) {
	v := Issue{Title: "Full invented task", ShortTitle: "Compact name"}
	if v.Content().ShortTitle != v.ShortTitle || v.WithCIOutcome(CIIssueOutcome{}).ShortTitle != v.ShortTitle {
		t.Fatal("authored name lost")
	}
	p := IssuePatch{ShortTitle: new(v.ShortTitle)}
	clone := p.Clone()
	*clone.ShortTitle = "different"
	if *p.ShortTitle != v.ShortTitle {
		t.Fatal("patch aliases short title")
	}
	budget := Issue{Title: "Invented task"}
	raw, err := json.Marshal(budget.Content())
	if err != nil {
		t.Fatal(err)
	}
	budget.Body = strings.Repeat("b", IssueBytes-len(raw))
	if err := CheckIssueBudget(budget); err != nil {
		t.Fatal("boundary fixture is too large", err)
	}
	budget.ShortTitle = "x"
	if CheckIssueBudget(budget) == nil {
		t.Fatal("authored short title excluded from budget")
	}
	var old Issue
	if json.Unmarshal([]byte(`{"title":"Old invented task"}`), &old) != nil || old.ShortTitle != "" {
		t.Fatal("old record changed")
	}
	oldRaw, _ := json.Marshal(old)
	if strings.Contains(string(oldRaw), "short_title") {
		t.Fatal("empty field changed released wire shape")
	}
	record := IssueImportRecord{Title: v.Title, ShortTitle: v.ShortTitle}
	if record.Issue(IssueImportSource{}).ShortTitle != v.ShortTitle {
		t.Fatal("export/import field lost")
	}
}

func TestIssueShortTitleLeavesStoredFullTitleAlone(t *testing.T) {
	// Historical full titles have no visibility constraint. Unrelated edits must
	// remain possible without a migration or a complete stored-record inventory.
	issue := Issue{Kind: IssueManual, Title: "\u200b"}
	if _, err := (IssuePatch{ShortTitle: new("Visible name")}).ApplyWorkspace(issue); err != nil {
		t.Fatal("legacy full title blocked an unrelated edit", err)
	}
}

func TestIssueShortTitleInvisibleRefusal(t *testing.T) {
	const want = "invalid_input: short_title is invisible - Add visible text, or clear it."
	for _, value := range []string{"  ", "\u200b", " \u200d\u2060\ufeff ", "\u0301\ufe0f", "\u115f\u1160\u3164\uffa0\u2800"} {
		err := ValidateIssueShortTitle(value)
		if err == nil || err.Error() != want {
			t.Fatalf("invisible name refusal = %v; want %q", err, want)
		}
	}
}
