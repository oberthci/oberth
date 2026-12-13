package gitcache

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

const waitedRef = "refs/heads/topic"

func readyReceive(t *testing.T) (*Cache, gateSession) {
	t.Helper()
	c, session, _ := gateFixture(t)
	record, err := readReservation(session.store)
	if err != nil {
		t.Fatal(err)
	}
	record.State = "ready"
	record.Event.Updates = []RefUpdate{{Ref: waitedRef}}
	if err = writeReservation(session.store, record); err != nil {
		t.Fatal(err)
	}
	return c, session
}

// phases runs the two gate calls Git makes before it moves a ref.
func phases(ctx context.Context, c *Cache, session gateSession) error {
	held := 0
	if err := c.gateOperation(ctx, session, gateRequest{Phase: "preparing"}, &held); err != nil {
		return err
	}
	if err := c.gateOperation(ctx, session, gateRequest{Phase: "prepared"}, &held); err != nil {
		return err
	}
	return c.gateOperation(ctx, session, gateRequest{Phase: "committed"}, &held)
}

func requirePublicationRefusal(t *testing.T, err error) {
	t.Helper()
	var refusal *gateError
	if !errors.As(err, &refusal) || refusal.detail != "another push is in progress. Try again after the other push finishes." {
		t.Fatal("busy publication lost its refusal", err)
	}
}

func TestPushWaitsForThePublicationOfItsRef(t *testing.T) {
	c, session := readyReceive(t)
	synctest.Test(t, func(t *testing.T) {
		end := c.beginPublication(session.store, waitedRef)
		done := make(chan error, 1)
		go func() { done <- phases(t.Context(), c, session) }()
		time.Sleep(c.budgets.publicationWait - time.Nanosecond)
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatal("push did not wait for the publication", err)
		default:
		}
		// The publication needs the store lock to finish.
		if err := c.lock(t.Context(), session.store); err != nil {
			t.Fatal("waiting push holds the store lock", err)
		}
		c.unlock(session.store)
		end()
		if err := <-done; err != nil {
			t.Fatal("push refused after the publication ended", err)
		}
	})
}

func TestPushWaitForAPublicationIsBounded(t *testing.T) {
	c, session := readyReceive(t)
	synctest.Test(t, func(t *testing.T) {
		defer c.beginPublication(session.store, waitedRef)()
		started := time.Now()
		requirePublicationRefusal(t, phases(t.Context(), c, session))
		if waited := time.Since(started); waited != 10*time.Second {
			t.Fatal("wrong publication wait", waited)
		}
	})
}

// A push of several refs has one bound for all their publications.
func TestPushWaitBoundCoversEveryRef(t *testing.T) {
	c, session := readyReceive(t)
	record, err := readReservation(session.store)
	if err != nil {
		t.Fatal(err)
	}
	record.Event.Updates = append(record.Event.Updates, RefUpdate{Ref: "refs/heads/second"})
	if err = writeReservation(session.store, record); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		time.AfterFunc(4*time.Second, c.beginPublication(session.store, waitedRef))
		defer c.beginPublication(session.store, "refs/heads/second")()
		waits := 0
		c.publicationWaiting = func() { waits++ }
		started := time.Now()
		requirePublicationRefusal(t, phases(t.Context(), c, session))
		if waited := time.Since(started); waits != 2 || waited != 10*time.Second {
			t.Fatal("second ref extended the wait", waits, waited)
		}
	})
}

func TestCallerEndsThePublicationWait(t *testing.T) {
	c, session := readyReceive(t)
	synctest.Test(t, func(t *testing.T) {
		defer c.beginPublication(session.store, waitedRef)()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		started := time.Now()
		if err := phases(ctx, c, session); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("ended caller got another answer", err)
		}
		if waited := time.Since(started); waited != time.Second {
			t.Fatal("push outlived its caller", waited)
		}
	})
}

func TestPushIgnoresThePublicationOfAnotherRef(t *testing.T) {
	c, session := readyReceive(t)
	synctest.Test(t, func(t *testing.T) {
		defer c.beginPublication(session.store, "refs/heads/other")()
		c.publicationWaiting = func() { t.Error("push waited for another ref") }
		if err := phases(t.Context(), c, session); err != nil {
			t.Fatal("another ref's publication refused the push", err)
		}
	})
}

// Publish ends its marker before its notices and again on return. The second
// end must not free a ref that the next publication has taken by then.
func TestPublicationEndsOnlyItself(t *testing.T) {
	c, session := readyReceive(t)
	first := c.beginPublication(session.store, waitedRef)
	if c.beginPublication(session.store, waitedRef) != nil {
		t.Fatal("two publications own one ref")
	}
	first()
	second := c.beginPublication(session.store, waitedRef)
	first()
	if c.refPublication(session.store, waitedRef) == nil {
		t.Fatal("a finished publication ended its successor")
	}
	second()
	if c.refPublication(session.store, waitedRef) != nil {
		t.Fatal("publication kept its ref")
	}
}
