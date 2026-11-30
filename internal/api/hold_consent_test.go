package api_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestHoldConsentScope(t *testing.T) {
	f := setup(t, nil)
	text := strings.Join(strings.Fields(servedSkillText(t, f)), " ")
	if !strings.Contains(text, "Consent does not bind a previously displayed Pod UID.") || !strings.Contains(text, "do not dispatch against a replacement; obtain a current-step decision first") {
		t.Fatal("guidance broadened Pod-specific consent")
	}
	w := rpc(f, "run_hold_exec", map[string]any{"id": "12345678", "step": "build", "argv": []string{"pwd"}, "expected_pod_uid": "pod-a"})
	h := f.bindings.RunHoldExec.Handler.(*fake.Handler[apicontract.RunHoldExecArgs, apicontract.ExecResult])
	inputs, _, calls := h.Observed()
	if !strings.Contains(w.Body.String(), `"isError":true`) || len(inputs) != 0 || calls != 0 {
		t.Fatal("unsupported Pod-specific intent reached dispatch", w.Body.String())
	}
}
