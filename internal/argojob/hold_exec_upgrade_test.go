package argojob_test

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldExecInputUpgradeBeforeRecording(t *testing.T) {
	for _, support := range []bool{false, true} {
		for _, input := range []string{"", "patch\n"} {
			t.Run(fmt.Sprintf("support=%t/input=%t", support, input != ""), func(t *testing.T) { checkHoldExecUpgrade(t, support, input) })
		}
	}
}

type holdExecUpgrade struct {
	support bool
	input   string
	execs   int
}

func checkHoldExecUpgrade(t *testing.T, support bool, input string) {
	f := liveResume(t)
	c := &holdExecUpgrade{support: support, input: input}
	f.pods.ExecFunc = c.transport(t, f)
	recorded := false
	e := newTestExecutor(t, f.config)
	_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Stdin: input, Command: []string{"cat"}, BeforeExec: func(context.Context) error { recorded = true; return nil }})
	if input != "" && !support {
		if err == nil || !strings.Contains(publicerr.Classify(err).Remedy(), "older helper") || recorded || c.execs != 0 {
			t.Fatal("unsupported input was dispatched or recorded", recorded, c.execs, err)
		}
	} else if err != nil || !recorded || c.execs != 1 {
		t.Fatal("supported inspection did not run once", recorded, c.execs, err)
	}
}

func (c *holdExecUpgrade) transport(t *testing.T, f *liveResumeFixture) func(context.Context, argojob.ExecRequest) error {
	base := actionableTransport(f, 1)
	return func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "status" && c.support {
			_, id := frameIdentity(q.Command)
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":1,\"operation_id\":%q,\"heldSince\":%q,\"ttl\":1200,\"remaining_ms\":60000,\"stdin_limit\":65536}\n", id, f.request.Hold.HeldSince.Format("2006-01-02T15:04:05Z07:00"))
			return err
		}
		if q.Command[1] == "exec" {
			c.checkCommand(t, q)
		}
		return base(ctx, q)
	}
}

func (c *holdExecUpgrade) checkCommand(t *testing.T, q argojob.ExecRequest) {
	c.execs++
	if slices.Contains(q.Command, "--stdin") != (c.input != "") || (q.In == nil) != (c.input == "") {
		t.Fatal("empty exec changed released command/transport shape", q.Command)
	}
	if q.In != nil {
		got, err := io.ReadAll(q.In)
		if err != nil || string(got) != c.input {
			t.Fatal("stdin changed", err)
		}
	}
}
