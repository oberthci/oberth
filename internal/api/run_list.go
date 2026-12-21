package api

import (
	"context"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

type runListInput struct {
	apicontract.Handler[apicontract.RunListArgs, apicontract.RunPage]
}

func (h runListInput) Prepare(ctx context.Context, c apicontract.Caller, q apicontract.RunListArgs) (apicontract.Call[apicontract.RunPage], error) {
	if q.Since == "" && (q.View == "failed-today" || q.View == "passed-today") && !q.Held {
		return nil, publicerr.New(publicerr.InvalidInput, "This view requires since.", "Provide the start of today as an RFC3339 timestamp.", nil)
	}
	if !q.Held || q.View != "running" {
		return h.Handler.Prepare(ctx, c, q)
	}

	// Running excludes held runs. Read the facets and validate the other selectors
	// through the normal authorized path, with at most one row to discard.
	q.Held, q.Limit = false, 1
	call, err := h.Handler.Prepare(ctx, c, q)
	if err != nil || call == nil {
		return call, err
	}
	return func(ctx context.Context) (apicontract.RunPage, error) {
		page, err := call(ctx)
		page.Runs = []apicontract.RunRecord{}
		page.Counts.Repositories = map[string]int{}
		page.Total, page.Offset, page.NextAfter, page.NextCursor = 0, 0, "", ""
		return page, err
	}, nil
}
