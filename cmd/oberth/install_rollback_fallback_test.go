package main

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRollbackRetainsNamedHoldAcrossAdminFallback(t *testing.T) {
	for _, fallback := range []string{"missing key", "refused", "empty"} {
		t.Run(fallback, func(t *testing.T) {
			source, notes, restart := fallbackHoldSource(t, fallback)
			got, err := source.rollbackHolds(t.Context())
			if err != nil || got.Count != 1 || got.Profile != "installed" || notes.Len() != 0 {
				t.Fatalf("named live hold lost across fallback: count=%d profile=%q err=%v notes=%q", got.Count, got.Profile, err, notes.String())
			}
			restart()
			got, err = source.liveHolds(t.Context())
			if err == nil || publicerr.Classify(err).Code() != publicerr.Forbidden || got.Count != 1 || notes.Len() != 0 {
				t.Fatalf("upgrade lost its refusal: count=%d err=%v notes=%q", got.Count, err, notes.String())
			}
		})
	}
}

// fallbackHoldSource names one live hold and then refuses the administrator;
// restart makes the next read see the named hold again.
func fallbackHoldSource(t *testing.T, fallback string) (*installationSnapshot, *bytes.Buffer, func()) {
	t.Helper()
	bindings := upgradeHoldBindings()
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "first"}}, {RunSummary: stepmodel.RunSummary{ID: "second"}}}}}
	lists := 0
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(context.Context) (apicontract.HoldPage, error) {
		lists++
		if lists > 1 {
			return apicontract.HoldPage{}, publicerr.New(publicerr.Forbidden, "Administrator changed.", "Use the previous administrator.", nil)
		}
		return apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{PodUID: "held", Generation: 1}}}}, nil
	}}
	_, remote, _ := installationTestRemote(t, bindings)
	previousBindings := fake.Bindings()
	previousBindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{}}
	if fallback == "refused" {
		previousBindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Error: publicerr.New(publicerr.Forbidden, "Administrator changed.", "Use the previous administrator.", nil)}
	}
	_, previous, _ := installationTestRemote(t, previousBindings)
	notes := &bytes.Buffer{}
	source := &installationSnapshot{remote: remote, holdNotes: notes, holdProfile: "installed", connectPrevious: func() (*client.Client, error) {
		if fallback == "missing key" {
			return nil, errors.New("previous key missing")
		}
		return previous, nil
	}}
	return source, notes, func() { lists = 0 }
}
