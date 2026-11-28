package client

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"io"
	"strings"
	"testing"
)

func TestCLIInteractionDecisionIsReadOnly(t *testing.T) {
	for _, action := range []string{"accept", "decline", "cancel", "EOF"} {
		t.Run(action, func(t *testing.T) { checkCLIReadOnlyDecision(t, action) })
	}
}

type decisionTestReader struct {
	Test   *testing.T
	Target apicontract.RunDecision
	Action string
	Calls  int
}

func (r *decisionTestReader) read(_ context.Context, target apicontract.RunDecision) (string, error) {
	r.Calls++
	if target != r.Target {
		r.Test.Fatal("prompt target changed", target)
	}
	if r.Action == "EOF" {
		return "", io.EOF
	}
	return r.Action, nil
}

func checkCLIReadOnlyDecision(t *testing.T, action string) {
	t.Helper()
	b := fake.Bindings()
	target := apicontract.RunDecision{RunID: strings.Repeat("a", 32), FixSHA: strings.Repeat("b", 40), ResumedFrom: strings.Repeat("c", 32), Revision: 1}
	b.RunNext.Handler = &fake.Handler[apicontract.RunNextArgs, apicontract.RunDecision]{Value: target}
	remote := testClient(t, handlerTransport(server(t, b)), nil)
	defer remote.Close()
	input, _ := json.Marshal(apicontract.RunNextArgs{ID: target.RunID})
	reader := decisionTestReader{Test: t, Target: target, Action: action}
	payload, refused, err := remote.CallDecision(t.Context(), definition(t, "run_next"), input, reader.read)
	if reader.Calls != 1 {
		t.Fatal("missing or repeated prompt", reader.Calls)
	}
	if action == "EOF" {
		if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	} else if err != nil || refused {
		t.Fatal(string(payload), refused, err)
	}
	h := b.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt])
	if args, _, calls := h.Observed(); len(args) != 0 || calls != 0 {
		t.Fatal("form executed rerun")
	}
	if action == "accept" {
		checkCLIExplicitRerun(t, remote, h, input)
	}
}

func checkCLIExplicitRerun(t *testing.T, remote *Client, h *fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt], input json.RawMessage) {
	t.Helper()
	if _, refused, err := remote.Call(t.Context(), definition(t, "run_rerun"), input); err != nil || refused {
		t.Fatal("explicit rerun required another form", err)
	}
	if _, _, calls := h.Observed(); calls != 1 {
		t.Fatal("explicit rerun did not execute once", calls)
	}
}
