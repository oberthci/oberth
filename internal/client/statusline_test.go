package client

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestStatusLineMatchesBridgeRows(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	page := footerPage(now)
	page.Runs[0].DisplayReason = reasonResumed
	page.Runs[0].Ref = "refs/heads/example\nbranch\u200b"
	var tree struct{ Children []json.RawMessage }
	if err := json.Unmarshal(footerRows(page, nil, now), &tree); err != nil {
		t.Fatal(err)
	}
	var words []string
	for _, child := range tree.Children {
		var node struct{ Children []string }
		if err := json.Unmarshal(child, &node); err != nil {
			t.Fatal(err)
		}
		words = append(words, node.Children...)
	}
	text := RunStatusLine(page, now.Add(time.Hour))
	if strings.Join(strings.Fields(text), " ") != strings.Join(strings.Fields(strings.Join(words, " ")), " ") {
		t.Fatal("CLI and bridge differ", text, words)
	}
	if len(strings.Split(text, "\n")) != 3 || strings.ContainsAny(text, "\r\u200b") {
		t.Fatal("run row gained a line/control", text)
	}
	if !strings.Contains(text, "42s") || !strings.Contains(text, reasonResumed) {
		t.Fatal("server clock or evidence reason lost", text)
	}
	if got := RunStatusLine(apicontract.RunPage{}, now); got != "Oberth: no runs" {
		t.Fatal(got)
	}
	page.ServerTime = time.Time{}
	if !strings.Contains(RunStatusLine(page, now), "42s") {
		t.Fatal("missing clock fallback")
	}
}
