package argojob

import (
	"bytes"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestRerunStartFailureLogsReason(t *testing.T) {
	for _, patchOnly := range []bool{false, true} {
		for _, mode := range []string{"missing command", "not executable", "missing directory", "delivery failed"} {
			t.Run(map[bool]string{false: "ordinary", true: "patch-only"}[patchOnly]+"/"+mode, func(t *testing.T) {
				checkRerunStartFailure(t, patchOnly, mode)
			})
		}
	}
}

func checkRerunStartFailure(t *testing.T, patchOnly bool, mode string) {
	t.Helper()
	o, _, _ := testHoldOwner(t)
	o.config.patchOnly = patchOnly
	configureRerunStartFailure(t, &o.runtime, mode)
	request := fixRequest(1, "start-failure")
	o.rerun = &request
	o.startAuthored(t.Context(), request)
	result := <-o.completed
	if !result.infrastructure {
		t.Fatal("fixture unexpectedly started user command", result)
	}
	o.completed <- result
	var diagnostic bytes.Buffer
	code := o.loop(t.Context(), nil, &diagnostic)
	wantCode := 127
	if mode == "delivery failed" {
		wantCode = 1
	}
	if code != wantCode || !o.closed || diagnostic.String() != "oberth-hold: command could not start\n" {
		t.Fatalf("failed start ended silently: code=%d closed=%v diagnostic=%q", code, o.closed, diagnostic.String())
	}
	receipt := o.results[1]
	if receipt.OperationID != request.OperationID || receipt.Outcome != "failed" || receipt.ExitCode != code {
		t.Fatal("failed start changed terminal receipt", receipt)
	}
}

func configureRerunStartFailure(t *testing.T, r *holdRuntime, mode string) {
	t.Helper()
	r.command = []string{filepath.Join(t.TempDir(), "missing")}
	r.commandEnv = controllertest.Environment()
	if mode == "not executable" || mode == "delivery failed" {
		binary := filepath.Join(t.TempDir(), "oberth")
		permissions := os.FileMode(0600)
		if mode == "delivery failed" {
			permissions = 0700
		}
		if err := testwait.WriteExecutable(binary, []byte("#!/bin/sh\nexit 1\n"), permissions); err != nil {
			t.Fatal(err)
		}
		r.command = []string{binary, "secretstore", "exec", "--", "unused"}
	}
	if mode == "missing directory" {
		r.command = []string{"sh", "-c", "exit 0"}
		r.cwd = filepath.Join(t.TempDir(), "missing")
	}
	r.streams = HoldIO{Out: io.Discard, Err: io.Discard}
}
