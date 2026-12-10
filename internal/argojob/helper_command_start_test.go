package argojob

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHoldSkipsCommandLaunchFailure(t *testing.T) {
	r, _ := testHoldRuntime(t)
	r.after = func(time.Duration) <-chan time.Time { t.Fatal("launch failure entered a hold"); return nil }
	if code := r.run(t.Context(), []string{filepath.Join(t.TempDir(), "missing")}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 127 {
		t.Fatal(code)
	}
}

func TestSecretCommandStartControlsOriginalAndRerunHold(t *testing.T) {
	for _, started := range []bool{false, true} {
		t.Run(map[bool]string{false: "delivery failed", true: "user command failed"}[started], func(t *testing.T) {
			r, _ := testHoldRuntime(t)
			script := "#!/bin/sh\nexit 1\n"
			if started {
				script = "#!/bin/sh\nprintf '\\001' >&3\nexit 1\n"
			}
			binary := filepath.Join(t.TempDir(), "oberth")
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			command := []string{binary, "secretstore", "exec", "--", "unused"}
			r.commandEnv = os.Environ()
			code, canceled, launched := r.runOriginal(t.Context(), command, HoldIO{Out: io.Discard, Err: io.Discard})
			if code != 1 || canceled || launched != started {
				t.Fatal("wrong user launch receipt", code, canceled, launched)
			}
			o, _, _ := testHoldOwner(t)
			request := fixRequest(1, "retry")
			o.runtime.command, o.runtime.commandEnv = command, os.Environ()
			o.runtime.streams = HoldIO{Out: io.Discard, Err: io.Discard}
			o.rerun = &request
			o.startAuthored(request)
			result := <-o.completed
			if closed := o.finishAuthored(t.Context(), result); closed == started {
				t.Fatal("infrastructure was held or user failure closed", closed, started)
			}
		})
	}
}
