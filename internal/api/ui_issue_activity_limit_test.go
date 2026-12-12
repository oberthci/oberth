package api_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestIssueActivityLimitExport(t *testing.T) {
	body := uiRequest(setup(t, nil), "/assets/issue-data.js").Body.String()
	prefix := fmt.Sprintf("\"use strict\";\nconst issueActivityLimit = %d;", model.IssueActivityLimit)
	if !strings.HasPrefix(body, prefix) {
		t.Fatal("activity asset must export the model limit in strict mode")
	}
	for _, file := range []string{"../service/issue_evidence.go", "../store/issue_activity.go", "../store/issue_events.go", "../stateport/fake/issue_evidence.go", "ui/issue-data.js", "ui/issues.js"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if strings.Contains(text, "min(50,") || strings.Contains(text, "LIMIT 50") || strings.Contains(text, "slice(0, 50)") || strings.Contains(text, "total === 50") {
			t.Fatal("copied activity limit", file)
		}
		if !strings.Contains(text, "IssueActivityLimit") && !strings.Contains(text, "issueActivityLimit") {
			t.Fatal("missing shared activity limit", file)
		}
	}
}
