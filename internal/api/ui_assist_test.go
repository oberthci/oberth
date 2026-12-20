//go:build !ci_go

package api_test

import (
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
	class := "assist-mark gave-up"
	switch want {
	case "opened", "resumed":
		class = "assist-mark opened"
	case "resumed, passed":
		class = "assist-mark fixed"
	}
	if mark["title"] != "assist: "+want || mark["aria-label"] != "assist: "+want || mark["role"] != "img" || mark["class"] != class {
		t.Fatal("wrong accessible state", row)
	}
}
