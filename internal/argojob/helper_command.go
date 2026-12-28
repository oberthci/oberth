package argojob

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/runtimeconfig"
)

// A supplied secret exec acknowledges a successful user-command Start on a
// private descriptor. Its own exit status alone cannot distinguish delivery
// failure from the same exit status returned by the user's command.
type commandStart struct {
	startTime       time.Time
	reader, writer  *os.File
	ready, readDone chan struct{}
	launched        atomic.Bool
}

func (r holdRuntime) authoredCommand(argv []string) (*exec.Cmd, *commandStart, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = r.cwd, r.commandEnv
	receipt := &commandStart{}
	if !runtimeconfig.SecretExecCommand(argv) {
		return cmd, receipt, nil
	}
	var err error
	receipt.reader, receipt.writer, err = os.Pipe()
	if err != nil {
		return nil, receipt, err
	}
	receipt.ready, receipt.readDone = make(chan struct{}), make(chan struct{})
	cmd.ExtraFiles = []*os.File{receipt.writer}
	cmd.Env = append(slices.DeleteFunc(cmd.Environ(), func(v string) bool { return strings.HasPrefix(v, runtimeconfig.HoldStartDeadlineEnv+"=") }), runtimeconfig.HoldCommandFDEnv+"=3")
	return cmd, receipt, nil
}

// Start the duration clock before a fast child can run. The timeout still
// waits for the user command's launch acknowledgement.
func (s *commandStart) start(cmd *exec.Cmd, now time.Time) error {
	s.startTime = now
	if err := cmd.Start(); err != nil {
		return err
	}
	if s.writer == nil {
		return nil
	}
	_ = s.writer.Close()
	go func() {
		defer close(s.readDone)
		var data [1]byte
		if n, _ := s.reader.Read(data[:]); n == 1 && data[0] == 1 {
			s.launched.Store(true)
			close(s.ready)
		}
	}()
	return nil
}

func (s *commandStart) awaitLaunch(done <-chan error) (error, bool) {
	if s.reader == nil {
		return nil, true
	}
	select {
	case <-s.ready:
		return nil, true
	case err := <-done:
		return err, false
	}
}

// Drain a buffered acknowledgement before closing; a failed wrapper must never
// leave the waiter blocked on a descriptor inherited by an unrelated process.
func (s *commandStart) finished() {
	if s.reader == nil {
		return
	}
	raw, err := s.reader.SyscallConn()
	if err == nil {
		_ = raw.Control(func(fd uintptr) {
			var data [1]byte
			if n, _ := syscall.Read(int(fd), data[:]); n == 1 && data[0] == 1 {
				s.launched.Store(true)
			}
		})
	}
	_ = s.reader.Close()
	<-s.readDone
}
func (s *commandStart) started() bool { return s.reader == nil || s.launched.Load() }
func (s *commandStart) close() {
	if s.reader != nil {
		_ = s.reader.Close()
	}
	if s.writer != nil {
		_ = s.writer.Close()
	}
}
