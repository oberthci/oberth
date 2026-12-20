package argojob

import (
	"context"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/stepmodel"
	"k8s.io/utils/clock"
)

// HoldIO preserves the original command's streams; helper diagnostics use Err.
type HoldIO struct {
	In       io.Reader
	Out, Err io.Writer
}
type holdRuntime struct {
	start           func([]string, string) (*inspection, error)
	quiesce         func(context.Context) error
	inspectCleanup  func(context.Context) (func(context.Context) error, error)
	root            string
	timingRoot      string
	socket          string
	listen          func(context.Context, string) (net.Listener, error)
	listener        net.Listener
	server          *holdServer
	submittedRoot   *os.Root
	sourceRoot      string
	env             func(string) string
	now             func() time.Time
	after           func(time.Duration) <-chan time.Time
	signals         <-chan os.Signal
	rerunPeer       func(net.Conn) bool
	command         []string
	streams         HoldIO
	cwd             string
	commandEnv      []string
	commandDuration time.Duration
	commandTimeout  time.Duration
	cpu             *stepmodel.CPUUsage
	cpuStatPath     string
}
type holdConfig struct {
	patchOnly      bool
	commandTimeout time.Duration
	attempt, limit int64
	ttl, notice    time.Duration
	uid            string
}

// RunHold is the executable entry for oberth-hold and internal-hold install.
func RunHold(ctx context.Context, args []string, streams HoldIO) int {
	runtime := holdRuntime{root: holdState, timingRoot: sourcecontract.HoldTimingDirectory, listen: bindHoldSocket}
	return holdEntry(ctx, args, streams, runtime)
}
func holdEntry(ctx context.Context, args []string, streams HoldIO, runtime holdRuntime) int {
	signals := make(chan os.Signal, 32)
	signal.Notify(signals)
	defer signal.Stop(signals)
	runtime.start, runtime.quiesce, runtime.env = startInspection, quiesceHoldProcesses, os.Getenv
	runtime.inspectCleanup = prepareHoldInspection
	runtime.now, runtime.after = clock.RealClock{}.Now, time.After
	runtime.signals, runtime.rerunPeer = signals, serverRerunPeer
	return runtime.dispatch(ctx, args, streams)
}
func (r holdRuntime) dispatch(ctx context.Context, args []string, streams HoldIO) int {
	if len(args) == 3 && args[0] == "install" && args[1] == "--to" {
		return installHold(args[2], streams.Err)
	}
	if len(args) >= 3 && args[0] == "run" && args[1] == "--" {
		return r.run(ctx, args[2:], streams)
	}
	return r.client(ctx, args, streams)
}
func installHold(to string, diagnostic io.Writer) int {
	err := InstallExecutable(filepath.Join(to, "oberth-hold"))
	if err != nil {
		return holdDiagnostic(diagnostic, 125, err)
	}
	return 0
}
func (r holdRuntime) configuration() (holdConfig, error) {
	var c holdConfig
	var err error
	c.attempt, err = strconv.ParseInt(r.env("OBERTH_HOLD_ATTEMPT"), 10, 64)
	if err != nil || c.attempt < 0 {
		return c, fmt.Errorf("invalid configuration")
	}
	c.limit, err = strconv.ParseInt(r.env("OBERTH_HOLD_LIMIT"), 10, 64)
	if err != nil || c.limit < 0 {
		return c, fmt.Errorf("invalid configuration")
	}
	c.ttl, err = r.holdTTL("OBERTH_HOLD_TTL")
	if err != nil {
		return c, err
	}
	c.notice, err = r.holdTTL("OBERTH_HOLD_NOTICE_TTL")
	c.uid = r.env("OBERTH_HOLD_POD_UID")
	if err != nil || c.uid == "" || r.env("OBERTH_HOLD_PROTOCOL") != "3" {
		return c, fmt.Errorf("invalid configuration")
	}
	c.patchOnly = r.env("OBERTH_HOLD_PATCH_ONLY") == "1"
	c.commandTimeout, err = holdCommandTimeout(r.env("OBERTH_HOLD_DEADLINE_SECONDS"))
	if err != nil {
		return c, err
	}
	return c, nil
}
func (r holdRuntime) holdTTL(key string) (time.Duration, error) {
	seconds, err := strconv.ParseInt(r.env(key), 10, 64)
	if err != nil || !admissioncontract.ValidHoldTTL(seconds) {
		return 0, fmt.Errorf("invalid configuration")
	}
	return time.Duration(seconds) * time.Second, nil
}
func (r holdRuntime) claim() error {
	info, err := os.Lstat(r.root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("state is not a directory")
	}
	f, err := os.OpenFile(filepath.Join(r.root, "entry"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		err = f.Close()
	}
	return err
}
func holdDiagnostic(w io.Writer, code int, err error) int {
	_, _ = fmt.Fprintln(w, "oberth-hold:", err)
	return code
}
func commandStatus(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return exit.ExitCode()
	}
	return 127
}
func (r holdRuntime) run(ctx context.Context, argv []string, streams HoldIO) int {
	c, err := r.configuration()
	if err != nil {
		return holdDiagnostic(streams.Err, 126, err)
	}
	if err = r.claim(); os.IsExist(err) {
		return holdDiagnostic(streams.Err, 70, fmt.Errorf("restarted; command not rerun"))
	}
	if err != nil {
		return holdDiagnostic(streams.Err, 125, err)
	}
	r.listener, err = r.listen(ctx, r.socketName(c.uid))
	if err != nil {
		return holdDiagnostic(streams.Err, 125, fmt.Errorf("%w; abandon the hold", err))
	}
	defer r.listener.Close()
	r.server = &holdServer{}
	go r.serve(ctx)
	if err := r.prepareSubmittedRoot(); err != nil {
		return holdDiagnostic(streams.Err, 125, err)
	}
	defer r.closeSubmittedRoot()
	r.cwd, _ = os.Getwd()
	r.commandEnv = os.Environ()
	cpuStart, cpuKnown := readCPUStat(r.cpuStatPath)
	started := r.now()
	r.command, r.streams = argv, streams
	r.commandTimeout = c.commandTimeout
	result, canceled, launched := r.runOriginal(ctx, argv, streams)
	r.commandDuration = max(0, r.now().Sub(started))
	r.finishCPUUsage(cpuStart, cpuKnown && launched, canceled, c.uid)
	result.infrastructure = !launched
	return r.finishOriginal(ctx, c, result, canceled)
}

func (r holdRuntime) finishOriginal(ctx context.Context, c holdConfig, result holdCommandResult, canceled bool) int {
	code := result.code
	if result.cleanupErr != nil {
		diagnostics := newHoldDiagnostics(r.streams.Err)
		defer close(diagnostics)
		result.reportCleanup(diagnostics)
		return code
	}
	if code == 0 || result.infrastructure || c.attempt != c.limit || canceled || r.canceled(ctx) {
		return code
	}
	c.patchOnly = c.patchOnly || result.timedOut
	return r.hold(ctx, c, code, r.streams.Err)
}

func (r holdRuntime) runOriginal(ctx context.Context, argv []string, streams HoldIO) (holdCommandResult, bool, bool) {
	cmd, receipt, err := r.authoredCommand(argv)
	if err != nil {
		return holdCommandResult{code: holdDiagnostic(streams.Err, 127, err)}, false, false
	}
	defer receipt.close()
	if r.commandTimeout > 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = streams.In, streams.Out, streams.Err
	if deadline, err := r.startupDeadline(); err != nil {
		return holdCommandResult{code: holdDiagnostic(streams.Err, 125, err)}, false, false
	} else if !deadline.IsZero() && !r.now().Before(deadline) {
		return holdCommandResult{code: 124}, false, false
	} else if receipt.reader != nil && !deadline.IsZero() {
		cmd.Env = append(cmd.Environ(), runtimeconfig.HoldStartDeadlineEnv+"="+deadline.Format(time.RFC3339Nano))
	}
	if r.commandTimeout > 0 && r.canceled(ctx) {
		return holdCommandResult{code: 143}, true, false
	}
	if err := cmd.Start(); err != nil {
		return holdCommandResult{code: holdDiagnostic(streams.Err, 127, err)}, false, false
	}
	receipt.parentStarted()
	result, canceled := r.waitOriginal(ctx, cmd, receipt)
	return result, canceled, receipt.started()
}
func routineHoldSignal(s os.Signal) bool {
	switch s {
	case syscall.SIGCHLD, syscall.SIGURG, syscall.SIGWINCH, syscall.SIGPIPE:
		return true
	}
	return false
}
func (r holdRuntime) canceled(ctx context.Context) bool {
	for {
		select {
		case s := <-r.signals:
			if !routineHoldSignal(s) {
				return true
			}
		case <-ctx.Done():
			return true
		default:
			return false
		}
	}
}
func (r holdRuntime) waitOriginal(ctx context.Context, cmd *exec.Cmd, receipt *commandStart) (holdCommandResult, bool) {
	done := r.commandResult(ctx, cmd, receipt)
	canceled := false
	canceledContext := ctx.Done()
	for {
		select {
		case result := <-done:
			return result, canceled
		case s := <-r.signals:
			if routineHoldSignal(s) {
				continue
			}
			canceled = true
			_ = cmd.Process.Signal(s)
		case <-canceledContext:
			canceledContext = nil
			canceled = true
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
	}
}

func (r *holdRuntime) prepareSubmittedRoot() error {
	if r.env("OBERTH_HOLD_SOURCE") != "1" {
		return nil
	}
	var err error
	r.submittedRoot, err = assistpatch.OpenSubmittedRoot(r.sourceDirectory())
	return err
}

func (r holdRuntime) closeSubmittedRoot() {
	if r.submittedRoot != nil {
		_ = r.submittedRoot.Close()
	}
}
