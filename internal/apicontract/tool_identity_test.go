package apicontract_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestToolAuthorityDiscoveryDocumentation(t *testing.T) {
	docs, err := os.ReadFile("../../docs/agents.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(docs)
	_, authority, ok := strings.Cut(text, "## Tool authority by identity\n")
	if !ok || !strings.Contains(authority, "`tools/list`") {
		t.Error("docs/agents.md must point to tools/list for the caller's current tool authority")
	}
	if strings.Contains(text, "| Tool |") {
		t.Error("docs/agents.md must not duplicate the tool registry as a hand-written table")
	}
	if regexp.MustCompile(`#\d+`).MatchString(text) {
		t.Error("docs/agents.md must not contain tracker issue numbers")
	}
	if !strings.Contains(text, pushRepairTable) {
		t.Error("push repair answers and reasons differ from docs/agents.md")
	}
}

const pushRepairTable = `For :push, each repair action has the following answer under the service's current guards:

| Repair action | :push | Reason |
| --- | --- | --- |
| Wait until held | yes | Own visible run; terminal also returns. |
| Hold list | yes | Passive read of own run's live holds. |
| Claim | yes | Opens own hold; attribution grants nothing. |
| Exec | yes | Own eligible hold; no secret step may follow. |
| Resume | yes | Own eligible hold; no secret step may follow. |
| Release | yes | Own branch run; release without rerun. |
| Cancel own run | yes | Own branch run; audit reason required. |
| Own events | yes | Own visible events only. |
| Renew | yes | Own live key; identity, scope and lifetime stay bounded. |
| Read issue of branch | no | Requires own live claim; branch name is insufficient. |
`
