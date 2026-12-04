package argojob

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilexec "k8s.io/client-go/util/exec"
)

type identityProbePods struct {
	Pods
	line  string
	uid   string
	pod   *core.Pod
	execs int
	exec  func(context.Context, ExecRequest) error
}

func (p *identityProbePods) Get(_ context.Context, name string, _ meta.GetOptions) (*core.Pod, error) {
	if p.pod != nil {
		return p.pod.DeepCopy(), nil
	}
	uid := p.uid
	if uid == "" {
		uid = "uid"
	}
	return &core.Pod{ObjectMeta: meta.ObjectMeta{Name: name, UID: types.UID(uid)}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(time.Unix(100, 0))}}}}}}, nil
}

func ownerLogLine(line string) string { return "1970-01-01T00:01:40Z " + line }

func (p *identityProbePods) Logs(_ context.Context, _ string, options core.PodLogOptions) (io.ReadCloser, error) {
	if options.Container != "main" || options.LimitBytes == nil || *options.LimitBytes != 128 || options.TailLines != nil || options.Follow || options.Previous || !options.Timestamps {
		return nil, fmt.Errorf("identity read did not request the main log head: %+v", options)
	}
	return io.NopCloser(strings.NewReader(p.line)), nil
}

func (p *identityProbePods) Exec(ctx context.Context, q ExecRequest) error {
	p.execs++
	if p.exec != nil {
		return p.exec(ctx, q)
	}
	code := (holdRuntime{}).client(ctx, q.Command[1:], HoldIO{Out: q.Out, Err: q.Err})
	if code != 0 {
		return utilexec.CodeExitError{Code: code}
	}
	return nil
}

func TestHoldOwnerIdentityReadsOnlyFirstLine(t *testing.T) {
	for _, line := range []string{"authored output\noberth-hold-owner pid=7 start=9\n", "oberth-hold-owner pid=7 start=9", "oberth-hold-owner pid=0 start=9\n", "oberth-hold-owner pid=7 start=0\n", "oberth-hold-owner pid=7 start=9 extra\n", strings.Repeat("x", 129) + "\n"} {
		pods := &identityProbePods{line: ownerLogLine(line)}
		e := newExecutor(Config{Pods: pods})
		t.Cleanup(e.queue.ShutDown)
		_, err := e.holdOwnerIdentity(t.Context(), model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "uid"}})
		if err == nil || pods.execs != 0 {
			t.Fatal("authored or incomplete first line enrolled an owner", line, err)
		}
	}
}

func TestHoldOwnerIdentityReplyAndTerminalFence(t *testing.T) {
	for _, identity := range []string{`{"pid":7,"start":9}`, `{"pid":8,"start":9}`, `{"pid":7,"start":10}`, `null`} {
		t.Run(identity, func(t *testing.T) {
			pods := &identityProbePods{line: ownerLogLine("oberth-hold-owner pid=7 start=9\n")}
			pods.exec = func(_ context.Context, q ExecRequest) error {
				if !strings.Contains(strings.Join(q.Command, " "), "--owner-pid 7 --owner-start 9") {
					t.Fatal("exec omitted the pinned identity", q.Command)
				}
				_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"held","generation":1,"owner":%s}`, identity)
				return err
			}
			e := newExecutor(Config{Pods: pods})
			t.Cleanup(e.queue.ShutDown)
			h := model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "uid", Generation: 1}}
			q := ExecRequest{Command: holdOperation(h, "capture", "test"), Out: io.Discard, Err: io.Discard}
			err := e.execHold(t.Context(), h, q)
			if identity == `{"pid":7,"start":9}` {
				if err != nil {
					t.Fatal("matching owner refused", err)
				}
				return
			}
			if !isOwnerChanged(err) {
				t.Fatal("mismatched or missing peer credentials accepted", err)
			}
			pods.line, h.Generation = "oberth-hold-owner pid=8 start=10\n", 99
			if err := e.execHold(t.Context(), h, q); !isOwnerChanged(err) || pods.execs != 1 {
				t.Fatal("later generation revived a dead owner", err, pods.execs)
			}
		})
	}
}
