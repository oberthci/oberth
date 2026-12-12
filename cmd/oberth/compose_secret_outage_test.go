package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func composedSecretOutage(ctx context.Context, output []byte, err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil &&
		bytes.Contains(output, []byte("Secret store is sealed.")) && !bytes.Contains(output, []byte("oberth-hold:"))
}

func TestComposedSecretOutageProbeProcess(t *testing.T) {
	switch os.Getenv("OBERTH_COMPOSE_OUTAGE_PROBE") {
	case "one":
		_, _ = os.Stdout.WriteString("Secret store is sealed.\n")
		os.Exit(1)
	case "other":
		os.Exit(7)
	}
}

func TestComposedSecretOutageRequiresStartedStoreRefusal(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	probe := func(role string) ([]byte, error) {
		command := exec.CommandContext(t.Context(), self, "-test.run=^TestComposedSecretOutageProbeProcess$")
		command.Env = append(os.Environ(), "OBERTH_COMPOSE_OUTAGE_PROBE="+role)
		return command.CombinedOutput()
	}
	output, failure := probe("one")
	if !composedSecretOutage(t.Context(), output, failure) {
		t.Fatal("real store refusal lost", failure, string(output))
	}
	_, missing := exec.CommandContext(t.Context(), filepath.Join(t.TempDir(), "missing-command")).CombinedOutput()
	_, wrongStatus := probe("other")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, item := range []struct {
		ctx    context.Context
		output []byte
		err    error
	}{
		{t.Context(), output, missing},
		{t.Context(), output, &os.PathError{Op: "fork/exec", Path: self, Err: syscall.EPERM}},
		{t.Context(), output, wrongStatus},
		{t.Context(), output, nil},
		{t.Context(), []byte("unrelated failure"), failure},
		{t.Context(), append([]byte("oberth-hold: "), output...), failure},
		{t.Context(), output, errors.New("unrelated process failure")},
		{canceled, output, failure},
	} {
		if composedSecretOutage(item.ctx, item.output, item.err) {
			t.Fatal("non-store or unstarted failure accepted", item.err, string(item.output))
		}
	}
}
