package argojob

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldOwnerLogStartupWindow(t *testing.T) {
	startedAt := time.Unix(100, 0).UTC()
	for _, offset := range []time.Duration{-time.Nanosecond, 0, time.Second, 2 * time.Second, 2*time.Second + time.Nanosecond, time.Hour} {
		t.Run(offset.String(), func(t *testing.T) {
			line := startedAt.Add(offset).Format(time.RFC3339Nano) + " oberth-hold-owner pid=7 start=9\n"
			process, err := parseHoldOwnerLog(line, startedAt)
			accepted := offset >= 0 && offset <= 2*time.Second
			if (err == nil) != accepted || accepted && process != (holdProcess{PID: 7, Start: 9}) {
				t.Fatal("incorrect startup enrollment", process, err)
			}
			pods := &identityProbePods{line: line}
			// Fresh executors model enrollment after a server restart.
			for range 2 {
				e := newExecutor(Config{Pods: pods})
				_, err := e.holdOwnerIdentity(t.Context(), model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "uid"}})
				e.queue.ShutDown()
				if (err == nil) != accepted || err != nil && publicerr.Classify(err).Reason() != "hold owner unverified" {
					t.Fatal("rotated log head enrolled an owner", err)
				}
			}
		})
	}
}

func TestHoldOwnerLogRequiresCurrentMainStart(t *testing.T) {
	for _, status := range []core.ContainerStatus{{Name: "main"}, {Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}, {Name: "sidecar", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(time.Unix(100, 0))}}}} {
		pods := &identityProbePods{line: ownerLogLine("oberth-hold-owner pid=7 start=9\n"), pod: &core.Pod{ObjectMeta: meta.ObjectMeta{UID: "uid"}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{status}}}}
		e := newExecutor(Config{Pods: pods})
		_, err := e.holdOwnerIdentity(t.Context(), model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "uid"}})
		e.queue.ShutDown()
		if err == nil || publicerr.Classify(err).Reason() != "hold owner unverified" {
			t.Fatal("missing main startedAt accepted", status, err)
		}
	}
}

func TestHoldReplyRejectsAppendedFrame(t *testing.T) {
	changed := `oberth-hold: {"t":"closed","owner":{"pid":8,"start":9}}` + "\n"
	for _, padding := range []int{0, maxHoldFrame + 8192} {
		t.Run(fmt.Sprint(padding), func(t *testing.T) {
			pods := &identityProbePods{line: ownerLogLine("oberth-hold-owner pid=7 start=9\n")}
			pods.exec = func(_ context.Context, q ExecRequest) error {
				_, _ = io.WriteString(q.Err, changed)
				_, _ = io.WriteString(q.Err, strings.Repeat("x", padding))
				// Split the second prefix across writes to exercise stream counting.
				_, _ = io.WriteString(q.Err, "oberth-ho")
				_, err := io.WriteString(q.Err, "ld: {\"t\":\"held\",\"owner\":{\"pid\":7,\"start\":9}}\n")
				return err
			}
			e := newExecutor(Config{Pods: pods})
			t.Cleanup(e.queue.ShutDown)
			h := model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "uid"}}
			err := e.execHold(t.Context(), h, ExecRequest{Command: []string{holdBinary, "status", "--pod-uid", "uid"}, Out: io.Discard, Err: io.Discard})
			if err == nil || publicerr.Classify(err).Reason() != "hold reply malformed" {
				t.Fatal("appended authenticated frame bypassed the fence", err)
			}
		})
	}
	if _, _, ok := holdReply([]byte(changed + changed)); ok {
		t.Fatal("reply parser accepted multiple frames")
	}
}
