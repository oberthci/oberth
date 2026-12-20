//go:build linux

package gitcache_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

// The child stops at the opened-file boundary, while rsClaim owns seq.lock.
// Killing it there must leave the preceding ordinal readable, in both streams.
func TestReceiveRandomStopPublicationWorker(t *testing.T) {
	control := os.Getenv("OBERTH_COUNTER_STOP")
	if control == "" {
		return
	}
	stream := os.Getenv("OBERTH_COUNTER_STREAM")
	rsFileOpened = func(path string) {
		if filepath.Base(path) == stream+"seq" {
			if err := syscall.Kill(os.Getpid(), syscall.SIGSTOP); err != nil {
				t.Fatal(err)
			}
			// Another thread can take the signal, so this one may run on for a
			// moment. Never let it finish the write before the process stops.
			time.Sleep(time.Minute) //nolint:forbidigo // The stopped process is killed here.
		}
	}
	if _, err := rsClaim(control, stream, "publication"); err != nil {
		t.Fatal(err)
	}
	t.Fatal("counter writer did not stop")
}

func TestReceiveRandomStopPublication(t *testing.T) {
	for _, writer := range []string{"go", "transport", "git", "hook"} {
		t.Run(writer, func(t *testing.T) {
			control := t.TempDir()
			stream := ""
			if writer == "transport" {
				stream = "t"
			}
			rsWrite(t, filepath.Join(control, "target"), "0")
			path := filepath.Join(control, stream+"seq")
			rsWrite(t, path, "40")
			rsStopWriter(t, rsPublicationCommand(t, control, writer, stream))
			previous, err := rsCount(path)
			if err != nil || previous != 40 {
				t.Errorf("killed writer changed published ordinal: got %d, %v; want 40", previous, err)
			}
			next, err := rsClaim(control, stream, "next-phase")
			if err != nil || next != 41 {
				t.Fatalf("next phase ordinal: got %d, %v; want 41", next, err)
			}
		})
	}
}

func rsPublicationCommand(t *testing.T, control, writer, stream string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	var cmd *exec.Cmd
	if writer == "go" || writer == "transport" {
		binary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd = exec.CommandContext(ctx, binary, "-test.run=^TestReceiveRandomStopPublicationWorker$")
		cmd.Env = append(os.Environ(), "OBERTH_COUNTER_STOP="+control, "OBERTH_COUNTER_STREAM="+stream)
	} else {
		body := rsGitWrapper(control, "/bin/true")
		if writer == "hook" {
			body = rsHookWrapper(control, "/bin/true")
		}
		// Bash applies output redirections before entering a function.
		// Stop the real wrapper's numeric counter write at that boundary.
		body = strings.Replace(body, "#!/bin/bash\n", "#!/bin/bash\n"+rsStopCounterWrite, 1)
		wrapper := filepath.Join(control, writer)
		if err := testwait.WriteExecutable(wrapper, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		cmd = exec.CommandContext(ctx, "/bin/bash", wrapper)
	}
	return cmd
}

func rsStopWriter(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	var status syscall.WaitStatus
	_, err := syscall.Wait4(cmd.Process.Pid, &status, syscall.WUNTRACED, nil)
	if err != nil || !status.Stopped() || status.StopSignal() != syscall.SIGSTOP {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("writer did not reach opened-file boundary: %v, %v: %s", status, err, output.String())
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("killed writer succeeded")
	}
}

const rsStopCounterWrite = `echo() {
	if [ "$#" = 1 ] && [ "$1" = 41 ]; then kill -STOP "$BASHPID"; fi
	builtin echo "$@"
}
printf() {
	if [ "$#" = 2 ] && [ "$2" = 41 ]; then kill -STOP "$BASHPID"; fi
	builtin printf "$@"
}
`

// Neither counter implementation may recover malformed state by restarting
// at ordinal one: that silently moves the seeded crash to a different event.
func TestReceiveRandomStopInvalidCounter(t *testing.T) {
	for _, body := range []string{"", "not-a-counter\n", "40\n41", "40\n42\n", "40\ninvalid\n41\n"} {
		for _, writer := range []string{"go", "transport", "git", "hook"} {
			t.Run(fmt.Sprintf("%s/%s", writer, strconv.Quote(body)), func(t *testing.T) {
				rsInvalidCounter(t, writer, body)
			})
		}
	}
}

func rsInvalidCounter(t *testing.T, writer, body string) {
	t.Helper()
	control := t.TempDir()
	rsWrite(t, filepath.Join(control, "target"), "0")
	stream := ""
	if writer == "transport" {
		stream = "t"
	}
	path := filepath.Join(control, stream+"seq")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if writer == "go" || writer == "transport" {
		if _, err := rsClaim(control, stream, "invalid"); err == nil {
			t.Fatal("malformed counter accepted")
		}
	} else {
		script := rsGitWrapper(control, "/bin/true")
		if writer == "hook" {
			script = rsHookWrapper(control, "/bin/true")
		}
		cmd := exec.CommandContext(t.Context(), "/bin/bash", "-c", script)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "event sequence:") {
			t.Fatalf("malformed counter not rejected: %v: %s", err, out)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != body {
		t.Fatalf("malformed counter overwritten: %q, %v", got, err)
	}
}

// Go, Git and hooks share the main ordinal; transport has its own stream.
// Publication must not introduce events or restart either sequence.
func TestReceiveRandomStopOrdinals(t *testing.T) {
	control := t.TempDir()
	rsWrite(t, filepath.Join(control, "target"), "0")
	rsWrite(t, filepath.Join(control, "seq"), "40")
	rsWrite(t, filepath.Join(control, "tseq"), "90")
	if n, err := rsClaim(control, "", "before-wrappers"); err != nil || n != 41 {
		t.Fatalf("Go ordinal: %d, %v; want 41", n, err)
	}
	for _, script := range []string{rsGitWrapper(control, "/bin/true"), rsHookWrapper(control, "/bin/true")} {
		if out, err := exec.CommandContext(t.Context(), "/bin/bash", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("wrapper: %v: %s", err, out)
		}
	}
	if n, err := rsClaim(control, rsTransportStream, "transport"); err != nil || n != 91 {
		t.Fatalf("transport ordinal: %d, %v; want 91", n, err)
	}
	main, err := rsCount(filepath.Join(control, "seq"))
	if err != nil || main != 45 {
		t.Fatalf("main ordinal: %d, %v; want 45", main, err)
	}
	data, err := os.ReadFile(filepath.Join(control, "events"))
	if err != nil {
		t.Fatal(err)
	}
	var ordinals []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		ordinals = append(ordinals, strings.Fields(line)[0])
	}
	if got := strings.Join(ordinals, " "); got != "41 42 43 44 45 t91" {
		t.Fatalf("event ordinals: %s", got)
	}
}

// rsFileOpened is set only by the isolated publication regression worker.
// It stops the counter append after opening its file and before writing bytes.
//
//nolint:gochecknoglobals // Only the isolated child sets this checkpoint, before claiming its counter.
var rsFileOpened func(string)

func rsWriteFile(path string, body []byte) error {
	// A killed writer may leave an unused temporary file, never a partial
	// published snapshot. The rename stays on the control directory's device.
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(body)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func rsCount(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) < 2 || lines[len(lines)-1] != "" {
		return 0, errors.New("event sequence: incomplete counter")
	}
	var n int
	for i, line := range lines[:len(lines)-1] {
		value, err := strconv.Atoi(line)
		if err != nil || value < 0 || i > 0 && value != n+1 {
			return 0, errors.New("event sequence: invalid counter")
		}
		n = value
	}
	return n, nil
}
