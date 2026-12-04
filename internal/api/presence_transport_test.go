package api_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestMCPCallsExposeOnlyMemoryPresence(t *testing.T) {
	var calls uint64
	var now func() time.Time
	f := setup(t, func(config *api.Config, b *apicontract.Bindings) {
		now = config.Runtime.Now
		b.IssueList.Handler = apicontract.HandlerFunc[apicontract.IssueListArgs, apicontract.IssuePage](func(ctx context.Context, c apicontract.Caller, _ apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
			return func(ctx context.Context) (apicontract.IssuePage, error) {
				p := apicontract.Presence(ctx)
				if p == nil {
					return apicontract.IssuePage{}, errors.New("transport presence missing")
				}
				// Use the latest call's own timestamp; the fixture clock is injected.
				agents := p.Online(c.Actor, now())
				last := p.LastCall(c.Actor, c.Actor.Identity, "", now())
				if last == nil {
					return apicontract.IssuePage{}, errors.New("call missing")
				}
				calls = last.Calls
				return apicontract.IssuePage{Agents: &agents}, nil
			}, nil
		})
	})
	for i := range 2 {
		assertSuccess(t, rpc(f, "issue_list", map[string]any{}))
		if calls != uint64(i+1) {
			t.Fatal(calls)
		}
	}
}
