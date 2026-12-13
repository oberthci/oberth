package gitcache

import "testing"

type panicReceiveFeedback struct{}

func (panicReceiveFeedback) Write([]byte) (int, error) {
	panic("receive feedback failed")
}

func TestReceiveArrivalUnwindsOnPanic(t *testing.T) {
	c := releaseGateCache(t)
	const repo = "origin/team/widget"
	store, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	release, err := c.BeginReceive(t.Context(), ReceiveRequest{Repository: repo})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	func() {
		defer func() {
			if got := recover(); got != "receive feedback failed" {
				t.Fatalf("feedback panic = %v", got)
			}
		}()
		_, _ = c.BeginReceive(t.Context(), ReceiveRequest{Repository: repo, Diagnostics: panicReceiveFeedback{}})
	}()
	requireArrived(t, c, store, false)
}
