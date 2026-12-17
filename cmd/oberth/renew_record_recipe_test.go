package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestRenewalRecordReissueRecipeParses(t *testing.T) {
	// TestRenewalWithoutRecordNeedsReissue pins this recipe in the service refusal.
	const recipe = "oberth uplink cert --identity <identity> --fingerprint <fingerprint> --csr '<csr>'"
	_, csr := renewalKey(t)
	words := remedyWords(t, strings.NewReplacer("<identity>", "reader", "<fingerprint>", "SHA256:fixture", "<csr>", string(csr)).Replace(recipe))
	row, tail, found := findCommand(commands(), words[1:])
	if !found || row.definition.Name != "uplink_cert" {
		t.Fatal("recipe command not found", words)
	}
	raw, problems := row.toolArgs(t.Context(), tail, strings.NewReader(""), nil)
	var args apicontract.UplinkCertArgs
	if len(problems) != 0 || json.Unmarshal(raw, &args) != nil || args.Identity != "reader" || args.Fingerprint != "SHA256:fixture" || args.CSR != string(csr) {
		t.Fatal("reissue recipe did not parse", problems, string(raw))
	}
}
