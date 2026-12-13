package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (s *installationSnapshot) liveHolds(ctx context.Context) (installer.HoldSummary, error) {
	summary, err := readLiveHolds(ctx, s.remote)
	if s.connectPrevious != nil && err != nil && (publicerr.Classify(err).Code() == publicerr.Forbidden || holdServerUnreachable(err)) {
		previous, previousErr := s.previousClient()
		if previousErr != nil {
			return installer.HoldSummary{}, previousErr
		}
		summary, err = readLiveHolds(ctx, previous)
	}
	if ctx.Err() == nil && holdServerUnreachable(err) {
		if s.holdNotes != nil {
			_, err = fmt.Fprintln(s.holdNotes, "Live hold check skipped: server unreachable; continuing recovery.")
			return installer.HoldSummary{}, err
		}
		return installer.HoldSummary{}, nil
	}
	summary.Profile = s.holdProfile
	return summary, err
}

// A failed dial proves that no server can serve holds. Permission, protocol,
// certificate, timeout and cancellation errors keep their normal refusals.
func holdServerUnreachable(err error) bool {
	var operation *net.OpError
	if !errors.As(err, &operation) || operation.Op != "dial" || operation.Timeout() || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var dns *net.DNSError
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.As(err, &dns)
}

func readLiveHolds(ctx context.Context, remote *client.Client) (installer.HoldSummary, error) {
	ctx = client.WithoutReconnect(ctx)
	q := apicontract.RunListArgs{Held: true, Limit: 100}
	summary := installer.HoldSummary{}
	for {
		var page apicontract.RunPage
		if err := remote.Invoke(ctx, "run_list", q, &page); err != nil {
			return installer.HoldSummary{}, err
		}
		for _, run := range page.Runs {
			var holds apicontract.HoldPage
			if err := remote.Invoke(ctx, "run_hold_list", apicontract.RunHoldListArgs{ID: run.ID}, &holds); err != nil {
				return installer.HoldSummary{}, err
			}
			for _, hold := range holds.Holds {
				hold.RunID = run.ID
				summary.Add(hold)
			}
		}
		if page.NextCursor == "" {
			return summary, nil
		}
		q.Before = page.NextCursor
	}
}
