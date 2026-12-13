package main

import (
	"context"
	"errors"
	"io"
	"k8s.io/utils/clock"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/runtimeconfig"
)

// Run the production post-delivery callback with logical time and a harmless
// real child. No store, token or secret is accessed by this portable test.
func TestSecretCommandOriginalStartCutoff(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cutoff := start.Add(time.Minute)
	for _, tc := range []secretStartCase{
		{"on time", cutoff.Format(time.RFC3339Nano), 59 * time.Second, 0},
		{"at bound", cutoff.Format(time.RFC3339Nano), time.Minute, 124},
		{"delivery crosses bound", cutoff.Format(time.RFC3339Nano), 61 * time.Second, 124},
		{"malformed", "invalid", time.Second, 125},
		{"zero", time.Time{}.Format(time.RFC3339Nano), time.Second, 125},
		{"explicit rerun", "", 2 * time.Minute, 0},
	} {
		t.Run(tc.name, func(t *testing.T) { checkSecretCommandCutoff(t, tc, start) })
	}
}

type secretStartCase struct {
	name, raw string
	age       time.Duration
	code      int
}

func checkSecretCommandCutoff(t *testing.T, tc secretStartCase, start time.Time) {
	t.Helper()

	t.Setenv(runtimeconfig.HoldStartDeadlineEnv, tc.raw)
	t.Setenv(runtimeconfig.HoldCommandFDEnv, "3")
	marker := filepath.Join(t.TempDir(), "launched")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	app := application{env: os.Getenv, diagnostic: io.Discard}
	command := exec.CommandContext(t.Context(), "sh", "-c", `test -z "$OBERTH_HOLD_START_DEADLINE$OBERTH_HOLD_COMMAND_FD" && echo yes > "$1"`, "sh", marker)
	err = app.runDeliveredSecretCommand(t.Context(), command, writer, func() time.Time { return start.Add(tc.age) })
	code := 0
	if err != nil {
		var ok bool
		code, ok = stepExitCode(err)
		if !ok {
			t.Fatal("callback returned unclassified error", err)
		}
	}
	if code != tc.code {
		t.Errorf("actual user Start ignored original cutoff: got %d want %d", code, tc.code)
	}
	_ = writer.Close()
	ack, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(marker)
	if tc.code == 0 {
		if statErr != nil || len(ack) != 1 || ack[0] != 1 {
			t.Error("on-time Start or acknowledgement missing", statErr, ack)
		}
	} else if !os.IsNotExist(statErr) || len(ack) != 0 {
		t.Error("refused callback launched or acknowledged user command", statErr, ack)
	}
}

func TestSecretDeliveryCutoffLeavesExecutionContextAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cutoff := (clock.RealClock{}).Now().Add(3 * time.Second)
		app := application{env: func(string) string { return cutoff.Format(time.RFC3339Nano) }}
		fetch, cancel, err := app.secretDeliveryContext(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer cancel()
		<-fetch.Done()
		if !errors.Is(fetch.Err(), context.DeadlineExceeded) || t.Context().Err() != nil || (clock.RealClock{}).Now() != cutoff {
			t.Fatal("startup cutoff changed execution context", fetch.Err(), t.Context().Err())
		}
	})
}
