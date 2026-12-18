package app_test

import (
	"github.com/oberthci/oberth/internal/app"
	"strings"
	"testing"
)

func TestCLIHoldPushReceiptNamesWait(t *testing.T) {
	for _, state := range []string{"started", "accepted"} {
		out := app.PushResult{Outcomes: []app.Outcome{{RunID: "deadbeef", Ref: "refs/heads/topic", State: state}}}
		if text := strings.Join(out.Lines(), "\n"); !strings.Contains(text, "next: oberth run wait deadbeef") {
			t.Fatal(text)
		}
	}
}
