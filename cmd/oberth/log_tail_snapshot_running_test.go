package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLogTailRunningSnapshotDoesNotWait(t *testing.T) {
	for _, named := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "named"}[named], func(t *testing.T) {
			reader, run, entry, svc := unassistedLogFixture(t)
			if err := captureUnassistedLog(t.Context(), reader, run.ID, entry); err != nil {
				t.Fatal(err)
			}
			app, out, diagnostic := fixture(t, svc.Bindings())
			waits := 0
			app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
			args := []string{"log", run.ID}
			if named {
				args = append(args, "build")
			}
			args = append(args, "--tail")
			if code := app.run(t.Context(), args); code != 0 || waits != 0 || diagnostic.Len() != 0 || strings.Count(out.String(), "unassisted final output\n") != 1 {
				t.Fatal("running tail must return its current snapshot", code, waits, out.String(), diagnostic.String())
			}
		})
	}
}
