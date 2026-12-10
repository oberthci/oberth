package argojob

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/oberthci/oberth/internal/runtimeconfig"
)

// A supplied secret exec acknowledges a successful user-command Start on a
// private descriptor. Its own exit status alone cannot distinguish delivery
// failure from the same exit status returned by the user's command.
type commandStart struct{ reader, writer *os.File }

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
	if err = syscall.SetNonblock(int(receipt.reader.Fd()), true); err != nil {
		receipt.close()
		return nil, receipt, err
	}
	cmd.ExtraFiles = []*os.File{receipt.writer}
	cmd.Env = append(cmd.Environ(), runtimeconfig.HoldCommandFDEnv+"=3")
	return cmd, receipt, nil
}

func (s *commandStart) parentStarted() {
	if s.writer != nil {
		_ = s.writer.Close()
	}
}
func (s *commandStart) started() bool {
	if s.reader == nil {
		return true
	}
	var data [1]byte
	// After Wait, any acknowledgement is already buffered. Never wait for a
	// descriptor inherited by an unrelated descendant of a failed wrapper.
	raw, err := s.reader.SyscallConn()
	if err != nil {
		return false
	}
	n := 0
	if err = raw.Control(func(fd uintptr) { n, _ = syscall.Read(int(fd), data[:]) }); err != nil {
		return false
	}
	return n == 1 && data[0] == 1
}
func (s *commandStart) close() {
	if s.reader != nil {
		_ = s.reader.Close()
	}
	if s.writer != nil {
		_ = s.writer.Close()
	}
}
