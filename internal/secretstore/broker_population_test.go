package secretstore

import (
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/utils/clock"
)

func TestBrokerRestartPopulationSpreadsAtCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := (clock.RealClock{}).Now()
		slots := make(chan struct{}, 32)
		var passed, failed atomic.Int32
		transport := roundTrip(func(*http.Request) (*http.Response, error) {
			if (clock.RealClock{}).Now().Sub(started) < 52*time.Second {
				return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
			}
			select {
			case slots <- struct{}{}:
				time.Sleep(100 * time.Millisecond) //nolint:forbidigo // synctest owns the delivery clock.
				<-slots
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"value":"Zml4dHVyZQ=="}`))}, nil
			default:
				return &http.Response{StatusCode: 503, Header: http.Header{BrokerOutcomeHeader: []string{"capacity"}}, Body: http.NoBody}, nil
			}
		})
		var jobs sync.WaitGroup
		for range 1000 {
			jobs.Go(func() {
				c, err := New(Connection{URL: "https://broker.invalid", Transport: transport})
				if err != nil {
					failed.Add(1)
					return
				}
				defer c.Close()
				_, err = c.fetchBroker(t.Context(), []byte("fixture"), []string{"registry/key"})
				if err != nil {
					failed.Add(1)
				} else {
					passed.Add(1)
				}
			})
		}
		jobs.Wait()
		elapsed := (clock.RealClock{}).Now().Sub(started)
		t.Logf("1000 simultaneous steps, 52s outage, 32 slots, 100ms deliveries: passed=%d failed=%d elapsed=%s", passed.Load(), failed.Load(), elapsed)
		if failed.Load() != 0 {
			t.Fatal("synchronized reconnects exhausted the shared deadline despite available service capacity")
		}
	})
}
