package main

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUpgradeCountsLiveHoldsAcrossRunPages(t *testing.T) {
	bindings := fake.Bindings()
	pages, lists := 0, 0
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Run: func(_ context.Context) (apicontract.RunPage, error) {
		pages++
		page := apicontract.RunPage{Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "held"}}}}
		if pages == 1 {
			page.NextCursor = "next"
		}
		return page, nil
	}}
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(_ context.Context) (apicontract.HoldPage, error) {
		lists++
		return apicontract.HoldPage{Holds: []model.LiveHold{{}, {}}}, nil
	}}
	_, remote, _ := installationTestRemote(t, bindings)
	count, err := (&installationSnapshot{remote: remote}).liveHolds(t.Context())
	if err != nil || count != 4 || pages != 2 || lists != 2 {
		t.Fatal("upgrade did not count every hold", count, pages, lists, err)
	}
}
