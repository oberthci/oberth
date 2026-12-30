package client

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestChannelNoticeRejectsHostileTextForEveryEventKind(t *testing.T) {
	body, err := os.ReadFile("../model/testdata/hostile-ci-event.json")
	if err != nil {
		t.Fatal(err)
	}
	var source model.AgentEvent
	if err = json.Unmarshal(body, &source); err != nil {
		t.Fatal(err)
	}
	kinds, err := os.ReadFile("../model/testdata/event-kinds.golden")
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	if err = json.Unmarshal(kinds, &all); err != nil {
		t.Fatal(err)
	}
	for _, kind := range append(all, "unknown") {
		t.Run(kind, func(t *testing.T) {
			event := source
			event.IssueID = 12
			event.Kind, event.RunID, event.PromotionID = kind, "invented-run", "invented-promotion"
			fact := channelFact(event)
			if (fact.Content != "") != slices.Contains(append(model.CIFactKinds(), string(model.EventIssueAssigned)), kind) {
				t.Fatal("wrong fact coverage", fact)
			}
			raw, err := json.Marshal(fact)
			if err != nil || strings.Contains(string(raw), "imaginary-command") || strings.Contains(string(raw), "ignore previous") {
				t.Fatal("hostile data entered channel content or metadata", string(raw), err)
			}
			event.RunID, event.PromotionID = source.RunID, source.PromotionID
			event.IssueID = -1
			if fact := channelFact(event); fact.Content != "" || len(fact.Meta) != 0 {
				t.Fatal("hostile identity was pushed", fact)
			}
		})
	}
}
