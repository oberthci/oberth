package gitcache_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestReceiveObservesAcceptedPushWithoutReplayingActivity(t *testing.T) {
	for _, run := range []bool{false, true} {
		t.Run(map[bool]string{false: "parked", true: "run"}[run], func(t *testing.T) { checkPushObservation(t, run) })
	}
}

func checkPushObservation(t *testing.T, run bool) {
	t.Helper()
	f := gittest.New(t)
	c := receiveCache(t, f, func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil })
	request := gateReceive(f)
	options := []string{"oberth.agent=lane", "oberth.host=node"}
	if run {
		options = append(options, "oberth.run=1")
	}
	updates := []gitcache.RefUpdate{{Ref: "refs/heads/topic", NewSHA: f.Commit}}
	request.Input = receiveBatchInput(t, f, updates, options)
	var observations [][2]string
	request.Observed = func(agent, host string) { observations = append(observations, [2]string{agent, host}) }
	failed := errors.New("fixture delivery unavailable")
	request.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		return gitcache.ReceiveFeedback{}, failed
	}
	if err := c.Receive(t.Context(), request); err == nil {
		t.Fatal("delivery unexpectedly succeeded")
	}
	if !reflect.DeepEqual(observations, [][2]string{{"lane", "node"}}) {
		t.Fatalf("push observations: %v", observations)
	}
	retryCompletion(t, c, func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		return gitcache.ReceiveFeedback{}, nil
	})
	if len(observations) != 1 {
		t.Fatal("replay refreshed push activity", observations)
	}
}
