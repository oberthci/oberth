package api_test

import (
	"strings"
	"testing"
)

type stepMarkRow struct {
	Columns int
	Marks   []map[string]string
	Secret  bool
}

func checkStepAssistanceMark(t *testing.T, row stepMarkRow, want string) {
	t.Helper()
	if row.Columns != 3 || !row.Secret {
		t.Fatal("step columns or secret mark changed", row)
	}
	if want == "" {
		if len(row.Marks) != 0 {
			t.Fatal("count invented assistance state", row)
		}
		return
	}
	if len(row.Marks) != 1 {
		t.Fatal("missing wrench", row)
	}
	mark := row.Marks[0]
	if mark["title"] != "assist: "+strings.ReplaceAll(want, "-", " ") || mark["aria-label"] != "assist: "+strings.ReplaceAll(want, "-", " ") || mark["role"] != "img" || mark["class"] != "assist-mark "+want {
		t.Fatal("wrong accessible state", row)
	}
}
