package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"golang.org/x/sys/unix"
)

func decisionTerminal(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave
}

func TestCLIInteractionDecisionTerminal(t *testing.T) {
	for _, tc := range []struct{ input, decision string }{{"y\n", "fresh_run"}, {"n\n", "declined"}, {"\n", "cancelled"}, {"\x04", "cancelled"}} {
		t.Run(fmt.Sprintf("%s %q", tc.decision, tc.input), func(t *testing.T) { checkDecisionTerminal(t, tc.input, tc.decision) })
	}
}
func checkDecisionTerminal(t *testing.T, input, decision string) {
	t.Helper()
	b := fake.Bindings()
	app, out, diagnostic := fixture(t, b)
	master, slave := decisionTerminal(t)
	app.in = slave
	if _, err := master.WriteString(input); err != nil {
		t.Fatal(err)
	}
	code := app.run(t.Context(), []string{"run", "next", strings.Repeat("a", 32), "--json"})
	var got apicontract.RunDecision
	if code != 0 || json.Unmarshal(out.Bytes(), &got) != nil || got.Decision != decision {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	h := b.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt])
	if inputs, _, calls := h.Observed(); len(inputs) != 0 || calls != 0 {
		t.Fatal("terminal answer submitted CI")
	}
}

type interruptDecision struct{ cancel context.CancelFunc }

func (w interruptDecision) Write(data []byte) (int, error) {
	if strings.Contains(string(data), "[y/n") {
		w.cancel()
	}
	return len(data), nil
}

func TestCLIInteractionDecisionInterrupt(t *testing.T) {
	b := fake.Bindings()
	app, _, _ := fixture(t, b)
	_, app.in = decisionTerminal(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.diagnostic = interruptDecision{cancel: cancel}
	if code := app.run(ctx, []string{"run", "next", strings.Repeat("a", 32)}); code != 130 {
		t.Fatal("interrupted decision exit", code)
	}
	h := b.RunNext.Handler.(*fake.Handler[apicontract.RunNextArgs, apicontract.RunDecision])
	if _, _, calls := h.Observed(); calls != 2 {
		t.Fatal("interruption did not send a cancellation response", calls)
	}
	if _, _, calls := b.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt]).Observed(); calls != 0 {
		t.Fatal("interrupted decision submitted CI")
	}
}
