package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
)

func TestPromotionFailureOwnerReportsConcurrentPathsOnce(t *testing.T) {
	var logs []error
	s := &Service{c: Config{OnError: func(err error) { logs = append(logs, err) }}}
	ctx := s.promotionContext(t.Context(), "origin/team/widget", strings.Repeat("a", 40), "policy read")
	err := &gitport.UnavailableError{Op: "forge", Command: "fetch", Cause: errors.New("connection refused")}
	owner := gitport.PromotionFailureFrom(ctx)
	var paths sync.WaitGroup
	for range 2 {
		paths.Go(func() { owner.Log(err) })
	}
	paths.Wait()
	public := s.promotionGitFailure(ctx, err, promotionStart{})
	s.reportMovingFailure(fmt.Errorf("recovery: %w", public))
	if len(logs) != 1 || !strings.Contains(logs[0].Error(), "connection refused") {
		t.Fatal("promotion diagnostic owner reported more than once or lost cause")
	}
}

// A promotion that stopped waiting logs its own wait line; the shared fetch
// it started fails later and that failure still gets its one line.
func TestPromotionFailureOwnerLogsEachFailureOnce(t *testing.T) {
	var logs []error
	s := &Service{c: Config{OnError: func(err error) { logs = append(logs, err) }}}
	owner := gitport.PromotionFailureFrom(s.promotionContext(t.Context(), "origin/team/widget", strings.Repeat("a", 40), "policy read"))
	wait := &gitport.UnavailableError{Op: "forge", Cause: context.Canceled}
	late := &gitport.UnavailableError{Op: "forge", Command: "fetch", Cause: errors.New("connection refused")}
	for _, outage := range []*gitport.UnavailableError{wait, late, late, wait} {
		owner.Log(outage)
	}
	if len(logs) != 2 || !strings.Contains(logs[0].Error(), "operation cancelled") || !strings.Contains(logs[1].Error(), "connection refused") {
		t.Fatalf("owner lines %q; want the wait and the late failure once each", logs)
	}
}

func TestReportedPromotionKeepsIndependentWorkerFailure(t *testing.T) {
	for _, wrap := range []func(error) error{func(err error) error { return err }, func(err error) error { return fmt.Errorf("recovery: %w", err) }} {
		var logs []error
		s := &Service{c: Config{OnError: func(err error) { logs = append(logs, err) }}}
		ctx := s.promotionContext(context.Background(), "origin/team/widget", strings.Repeat("a", 40), "policy read")
		public := s.promotionGitFailure(ctx, &gitport.UnavailableError{Op: "git"}, promotionStart{})
		write := errors.New("fixture state write failed")
		s.reportMovingFailure(wrap(errors.Join(public, write)))
		if len(logs) != 2 || !errors.Is(logs[1], write) || strings.Contains(logs[1].Error(), "no promotion recorded") {
			t.Fatal("worker repeated promotion or lost independent state failure")
		}
		ordinary := errors.Join(errors.New("fixture ordinary failure"), write)
		s.reportMovingFailure(ordinary)
		if len(logs) != 3 || !errors.Is(logs[2], ordinary) {
			t.Fatal("ordinary joined failure logging changed")
		}
	}
}
