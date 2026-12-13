package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// rollbackHoldAnswer bounds each answer, not the whole list: a healthy server
// can need four seconds to probe the holds of one run.
const rollbackHoldAnswer = 5 * time.Second

func (s *installationSnapshot) liveHolds(ctx context.Context) (installer.HoldSummary, error) {
	summary, err := s.readHolds(ctx, 0)
	if ctx.Err() == nil && holdServerUnreachable(err) {
		if s.holdNotes != nil {
			_, err = fmt.Fprintln(s.holdNotes, "Live hold check skipped: server unreachable; continuing recovery.")
			return installer.HoldSummary{}, err
		}
		return installer.HoldSummary{}, nil
	}
	return summary, err
}

// rollbackHolds refuses only holds that the server named. Rollback is the way
// out of a broken server, so a failed read is reported once and never stops it.
func (s *installationSnapshot) rollbackHolds(ctx context.Context) (installer.HoldSummary, error) {
	summary, err := s.readHolds(ctx, rollbackHoldAnswer)
	if ctx.Err() != nil {
		return installer.HoldSummary{}, ctx.Err()
	}
	if err == nil || summary.Count > 0 {
		return summary, nil
	}
	if s.holdsUnread {
		return installer.HoldSummary{}, nil
	}
	s.holdsUnread = true
	_, err = fmt.Fprintln(s.holdNotes, "Live holds could not be checked; continuing rollback.")
	return installer.HoldSummary{}, err
}

// readHolds falls back to the previous administrator of a pending transition
// only when no live hold has already been named.
func (s *installationSnapshot) readHolds(ctx context.Context, answer time.Duration) (installer.HoldSummary, error) {
	summary, err := readLiveHolds(ctx, s.remote, answer)
	if summary.Count == 0 && s.connectPrevious != nil && err != nil && (publicerr.Classify(err).Code() == publicerr.Forbidden || holdServerUnreachable(err)) {
		previous, previousErr := s.previousClient()
		if previousErr != nil {
			return installer.HoldSummary{}, previousErr
		}
		summary, err = readLiveHolds(ctx, previous, answer)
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

// readLiveHolds returns the holds named before an error with that error.
// A zero answer limit keeps the client's own limits.
func readLiveHolds(ctx context.Context, remote *client.Client, answer time.Duration) (installer.HoldSummary, error) {
	ctx = client.WithoutReconnect(ctx)
	ask := func(name string, input, output any) error {
		if answer <= 0 {
			return remote.Invoke(ctx, name, input, output)
		}
		call, cancel := context.WithTimeout(ctx, answer)
		defer cancel()
		return remote.Invoke(call, name, input, output)
	}
	q := apicontract.RunListArgs{Held: true, Limit: 100}
	summary := installer.HoldSummary{}
	for {
		var page apicontract.RunPage
		if err := ask("run_list", q, &page); err != nil {
			return summary, err
		}
		for _, run := range page.Runs {
			switch run.Status {
			case stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled:
				continue
			}
			var holds apicontract.HoldPage
			if err := ask("run_hold_list", apicontract.RunHoldListArgs{ID: run.ID}, &holds); err != nil {
				return summary, err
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
