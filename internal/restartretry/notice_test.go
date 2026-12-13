package restartretry

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/utils/clock"
)

func TestNoticeWaitsPrintsOnceAndStops(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(map[bool]string{false: "announces", true: "stopped"}[stopped], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkNotice(t, stopped) })
		})
	}
}

type noticeWriter func([]byte) (int, error)

func (w noticeWriter) Write(data []byte) (int, error) { return w(data) }

func checkNotice(t *testing.T, stopped bool) {
	t.Helper()
	var out bytes.Buffer
	started := (clock.RealClock{}).Now()
	var announced time.Duration
	n := NewNotice(2*time.Second, noticeWriter(func(data []byte) (int, error) {
		announced = (clock.RealClock{}).Now().Sub(started)
		return out.Write(data)
	}), "waiting")
	time.Sleep(time.Second) //nolint:forbidigo // synctest owns this clock.
	if stopped {
		n.Stop()
	}
	time.Sleep(2 * time.Second) //nolint:forbidigo // synctest owns this clock.
	synctest.Wait()
	n.Stop()
	want := ""
	if !stopped {
		want = "waiting\n"
		if err := n.Show(); err != nil {
			t.Fatal(err)
		}
		if announced != 2*time.Second {
			t.Fatal("notice timing", announced)
		}
	}
	if out.String() != want {
		t.Fatalf("notice=%q want=%q", out.String(), want)
	}
}
