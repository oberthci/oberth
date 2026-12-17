package client

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelFinishedResultPreserved(t *testing.T) {
	for _, kind := range []string{"run.finished", "promotion.finished"} {
		for _, result := range []string{"passed", "failed", "cancelled", "interrupted"} {
			t.Run(kind+"/"+result, func(t *testing.T) {
				data, err := json.Marshal(map[string]string{"result": result})
				if err != nil {
					t.Fatal(err)
				}
				fact := channelFact(model.AgentEvent{ID: 1, Kind: kind, RunID: "invented-run", PromotionID: "invented-promotion", Data: data})
				if fact.Meta["result"] != result {
					t.Fatalf("finished result lost: want %q, got %+v", result, fact.Meta)
				}
			})
		}
	}
}

func TestChannelFinishedResultReachesPushAndCatchUp(t *testing.T) {
	for _, kind := range []string{"run.finished", "promotion.finished"} {
		t.Run(kind, func(t *testing.T) {
			event := model.AgentEvent{ID: 1, Kind: kind, RunID: "invented-run", PromotionID: "invented-promotion", Data: json.RawMessage(`{"result":"failed"}`)}
			page := apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{event}, NextAfterID: 1}}
			bindings := fake.Bindings()
			bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: page}
			b, _ := channelBootstrapBridge(t, bindings)
			if err := b.pushEvents(page); err != nil {
				t.Fatal(err)
			}
			if notices := channelNotices(t, b); len(notices) != 1 || notices[0].Meta["result"] != "failed" {
				t.Fatal("push lost finished result", notices)
			}
			history, err := b.channelCatchUp(t.Context(), 0)
			if err != nil || len(history.Facts) != 1 || history.Facts[0].Meta["result"] != "failed" {
				t.Fatal("catch-up lost finished result", history, err)
			}
		})
	}
}
