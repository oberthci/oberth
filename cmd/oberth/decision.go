package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"golang.org/x/sys/unix"
)

func (a application) decisionAnswer(ctx context.Context, target apicontract.RunDecision) (string, error) {
	_, ok := a.in.(interface{ Fd() uintptr })
	if !ok || !installationTerminal(a.in) {
		return "cancel", fmt.Errorf("run next requires an interactive terminal; use an interactive terminal to decide")
	}
	if _, err := fmt.Fprintf(a.diagnostic, "Run %q passed at fix %q. Request a fresh full unassisted run? [y/n, Enter cancels] ", target.RunID, target.FixSHA); err != nil {
		return "cancel", err
	}
	line, err := readDecisionLine(ctx, a.in)
	if err != nil {
		return "cancel", err
	}
	switch strings.ToLower(strings.TrimSpace(string(line))) {
	case "y", "yes":
		return "accept", nil
	case "n", "no":
		return "decline", nil
	default:
		return "cancel", nil
	}
}

func readDecisionLine(ctx context.Context, in io.Reader) (string, error) {
	line := []byte{}
	for len(line) <= 128 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		fds := []unix.PollFd{{Fd: int32(in.(interface{ Fd() uintptr }).Fd()), Events: unix.POLLIN}}
		_, err := unix.Poll(fds, 100)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return "", err
		}
		if fds[0].Revents == 0 {
			continue
		}
		var b [1]byte
		n, err := in.Read(b[:])
		if errors.Is(err, io.EOF) || n == 0 {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if b[0] == '\n' {
			break
		}
		line = append(line, b[0])
	}

	return string(line), nil
}

func (a application) callExplicit(ctx context.Context, remote *client.Client, call remoteCall) (json.RawMessage, bool, error) {
	if call.definition.Name == "run_next" {
		if !installationTerminal(a.in) {
			return nil, false, usageProblems{"run next requires an interactive terminal; use an interactive terminal to decide."}
		}
		return remote.CallDecision(ctx, call.definition, call.input, a.decisionAnswer)
	}
	if call.definition.Name == "run_wait" {
		return a.waitRun(ctx, remote, call)
	}
	return callRemote(ctx, remote, call)
}
