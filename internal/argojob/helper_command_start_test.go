package argojob

import (
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"path/filepath"
	"testing"
)

func TestSecretCommandStartControlsOriginalAndRerunHold(t *testing.T) {
	t.Setenv("OBERTH_HOLD_SOURCE", "outer-step")
	t.Setenv("OBERTH_SECRETSTORE_CONFIG", "outer-step")
	for _, started := range []bool{false, true} {
		t.Run(map[bool]string{false: "delivery failed", true: "user command failed"}[started], func(t *testing.T) {
			r, _ := testHoldRuntime(t)
			clean := "#!/bin/sh\n[ -z \"$OBERTH_HOLD_SOURCE$OBERTH_SECRETSTORE_CONFIG\" ] || exit 7\n"
			script := clean + "exit 1\n"
			if started {
				script = clean + "printf '\\001' >&3\nexit 1\n"
			}
			binary := filepath.Join(t.TempDir(), "oberth")
			if err := testwait.WriteExecutable(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			command := []string{binary, "secretstore", "exec", "--", "unused"}
			r.commandEnv = controllertest.Environment()
			result, canceled, launched := r.runOriginal(t.Context(), command, HoldIO{Out: io.Discard, Err: io.Discard})
			if result.code != 1 || canceled || launched != started {
				t.Fatal("wrong user launch receipt", result.code, canceled, launched)
			}
			o, _, _ := testHoldOwner(t)
			request := fixRequest(1, "retry")
			o.runtime.command, o.runtime.commandEnv = command, controllertest.Environment()
			o.runtime.streams = HoldIO{Out: io.Discard, Err: io.Discard}
			o.rerun = &request
			o.startAuthored(t.Context(), request)
			result = <-o.completed
			if result.code != 1 || result.infrastructure == started {
				t.Fatal("outer step changed rerun launch receipt", result.code, result.infrastructure, started)
			}
			if closed := o.finishAuthored(t.Context(), result); closed == started {
				t.Fatal("infrastructure was held or user failure closed", closed, started)
			}
		})
	}
}
