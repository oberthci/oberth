package argojob

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

type inspection struct {
	cmd         *exec.Cmd
	out, detail *os.File
	done        chan struct{}
	stopped     <-chan struct{}
	err         error
	git         *assistpatch.GitCheckpoint
	cleanup     func(context.Context) error
	gitRefusal  string
}

func startInspection(argv []string, input string) (*inspection, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(input)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, ow, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer ow.Close()
	detail, dw, err := os.Pipe()
	if err != nil {
		_ = out.Close()
		return nil, err
	}
	defer dw.Close()
	cmd.Stdout, cmd.Stderr = ow, dw
	if err = cmd.Start(); err != nil {
		_ = out.Close()
		_ = detail.Close()
		return nil, err
	}
	child := &inspection{cmd: cmd, out: out, detail: detail, done: make(chan struct{})}
	go func() { child.err = cmd.Wait(); close(child.done) }()
	return child, nil
}
func (o *holdOwner) execute(ctx context.Context, s *holdStream, child *inspection, timer <-chan time.Time) {
	defer child.out.Close()
	defer child.detail.Close()
	lost := make(chan struct{})
	var loss sync.Once
	lose := func() { loss.Do(func() { close(lost) }) }
	drained := make(chan struct{})
	go func() {
		var both sync.WaitGroup
		both.Add(2)
		go func() { defer both.Done(); drainHoldOutput(child.out, s, "out", lose) }()
		go func() { defer both.Done(); drainHoldOutput(child.detail, s, "err", lose) }()
		both.Wait()
		close(drained)
	}()
	go func() {
		var b [1]byte
		_, _ = s.conn.Read(b[:])
		if err := s.send(holdFrame{Type: "out"}); err != nil {
			lose()
		}
	}()
	frame := o.finishInspection(ctx, child, inspectionOutcome(child, timer, drained, lost))
	if frame.Type != "" {
		_ = s.send(frame)
	}
}

func inspectionOutcome(child *inspection, timer <-chan time.Time, drained, lost <-chan struct{}) holdFrame {
	select {
	case <-child.done:
		select {
		case <-drained:
			return inspectionEnd(holdFrame{Type: "exit", Code: commandStatus(child.err)}, child.stopped)
		case <-timer:
			return inspectionEnd(holdFrame{Type: "timeout"}, child.stopped)
		case <-child.stopped:
			return holdFrame{Type: "closed"}
		case <-lost:
		}
	case <-timer:
		return inspectionEnd(holdFrame{Type: "timeout"}, child.stopped)
	case <-child.stopped:
		return holdFrame{Type: "closed"}
	case <-lost:
	}
	return holdFrame{}
}
func drainHoldOutput(r io.Reader, s *holdStream, kind string, lose func()) {
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if sendErr := s.output(kind, buf[:n]); sendErr != nil {
				lose()
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func inspectionEnd(f holdFrame, stopped <-chan struct{}) holdFrame {
	select {
	case <-stopped:
		return holdFrame{Type: "closed"}
	default:
		return f
	}
}
