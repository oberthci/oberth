package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (s *installationSnapshot) liveHolds(ctx context.Context) (int, error) {
	count, err := countLiveHolds(ctx, s.remote)
	if s.connectPrevious != nil && err != nil && (publicerr.Classify(err).Code() == publicerr.Forbidden || holdServerUnreachable(err)) {
		previous, previousErr := s.previousClient()
		if previousErr != nil {
			return 0, previousErr
		}
		count, err = countLiveHolds(ctx, previous)
	}
	if ctx.Err() == nil && holdServerUnreachable(err) {
		if s.holdNotes != nil {
			_, err = fmt.Fprintln(s.holdNotes, "Live hold check skipped: server unreachable; continuing recovery upgrade.")
			return 0, err
		}
		return 0, nil
	}
	return count, err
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

func countLiveHolds(ctx context.Context, remote *client.Client) (int, error) {
	ctx = client.WithoutReconnect(ctx)
	q := apicontract.RunListArgs{Held: true, Limit: 100}
	count := 0
	for {
		var page apicontract.RunPage
		if err := remote.Invoke(ctx, "run_list", q, &page); err != nil {
			return 0, err
		}
		for _, run := range page.Runs {
			var holds apicontract.HoldPage
			if err := remote.Invoke(ctx, "run_hold_list", apicontract.RunHoldListArgs{ID: run.ID}, &holds); err != nil {
				return 0, err
			}
			for _, hold := range holds.Holds {
				// Unarmed-step rows have no Pod binding. Count unavailable armed
				// holds too, since an unreadable helper does not prove closure.
				if hold.PodUID != "" {
					count++
				}
			}
		}
		if page.NextCursor == "" {
			return count, nil
		}
		q.Before = page.NextCursor
	}
}
