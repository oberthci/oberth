package apicontract_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
)

// This asserts current authority; it is never an authorization input.
const toolIdentityTable = `| Tool | Uplink | Scoped uplink | Admin | Scoped admin | :push | Metrics |
| --- | --- | --- | --- | --- | --- | --- |
| access_allow | yes | yes | yes | yes | no | no |
| access_dismiss | no | no | yes | no | no | no |
| access_list | yes | yes | yes | yes | no | no |
| access_revoke | no | no | yes | no | no | no |
| admin_access_list | no | no | yes | no | no | no |
| admin_audit_record | no | no | yes | no | no | no |
| admin_idle | no | no | yes | no | no | no |
| admin_public_identity | no | no | yes | no | no | no |
| admin_readiness | no | no | yes | no | no | no |
| admin_version | no | no | yes | no | no | no |
| audit_list | no | no | yes | yes | no | no |
| client_renew | yes | yes | yes | yes | yes | no |
| commit_status | yes | yes | yes | yes | yes | no |
| commit_wait | yes | yes | yes | yes | yes | no |
| events_wait | yes | yes | yes | yes | yes | no |
| issue_append | yes | yes | yes | yes | yes | no |
| issue_close | yes | yes | yes | yes | no | no |
| issue_create | yes | yes | yes | yes | no | no |
| issue_delete | yes | yes | yes | yes | no | no |
| issue_get | yes | yes | yes | yes | yes | no |
| issue_get_many | yes | yes | yes | yes | no | no |
| issue_import | no | no | yes | no | no | no |
| issue_list | yes | yes | yes | yes | no | no |
| issue_lock | yes | yes | yes | yes | no | no |
| issue_reopen | yes | yes | yes | yes | no | no |
| issue_timeline | yes | yes | yes | yes | no | no |
| issue_update | yes | yes | yes | yes | no | no |
| promote | yes | yes | yes | yes | no | no |
| promote_retry | yes | yes | yes | yes | no | no |
| promote_status | yes | yes | yes | yes | no | no |
| promotion_list | yes | yes | yes | yes | no | no |
| publication_abandon | no | no | yes | no | no | no |
| publication_list | yes | yes | yes | yes | no | no |
| publish_retry | yes | yes | yes | yes | no | no |
| receive_outbox | no | no | yes | yes | no | no |
| repo_add | no | no | yes | no | no | no |
| repo_archive | no | no | yes | no | no | no |
| repo_key_remove | no | no | yes | no | no | no |
| repo_key_rotate | no | no | yes | no | no | no |
| repo_key_show | no | no | yes | no | no | no |
| repo_list | yes | yes | yes | yes | yes | no |
| repo_remove | no | no | yes | no | no | no |
| repo_unarchive | no | no | yes | no | no | no |
| repo_verify | no | no | yes | no | no | no |
| run_cancel | yes | yes | yes | yes | yes | no |
| run_check | yes | yes | yes | yes | no | no |
| run_get | yes | yes | yes | yes | yes | no |
| run_hold_release | yes | yes | yes | yes | yes | no |
| run_hold_claim | yes | yes | yes | yes | yes | no |
| run_hold_exec | yes | yes | yes | yes | yes | no |
| run_hold_list | yes | yes | yes | yes | yes | no |
| run_hold_stats | yes | yes | yes | yes | no | no |
| run_list | yes | yes | yes | yes | yes | no |
| run_logs | yes | yes | yes | yes | yes | no |
| run_next | yes | yes | yes | yes | no | no |
| run_patch | yes | yes | yes | yes | yes | no |
| run_purge | no | no | yes | no | no | no |
| review_record | yes | yes | yes | yes | no | no |
| run_rerun | yes | yes | yes | yes | no | no |
| run_resume | yes | yes | yes | yes | yes | no |
| run_wait | yes | yes | yes | yes | yes | no |
| schedule_list | yes | yes | yes | yes | no | no |
| schedule_pause | no | no | yes | yes | no | no |
| schedule_resume | no | no | yes | yes | no | no |
| schedule_trigger | no | no | yes | yes | no | no |
| secret_put | no | no | yes | no | no | no |
| sync | yes | yes | yes | yes | no | no |
| sync_status | yes | yes | yes | yes | no | no |
| system_status | yes | yes | yes | yes | no | no |
| uplink_add | no | no | yes | no | no | no |
| uplink_cert | no | no | yes | no | no | no |
| uplink_invite | no | no | yes | no | no | no |
| uplink_list | no | no | yes | no | no | no |
| uplink_revoke | no | no | yes | no | no | no |
| uplink_rotate | no | no | yes | no | no | no |
| uplink_scope | no | no | yes | no | no | no |
| upstream_add | no | no | yes | no | no | no |
| upstream_list | no | no | yes | no | no | no |
| upstream_provide_key | no | no | yes | no | no | no |
| upstream_remove | no | no | yes | no | no | no |
| workflow_capability_get | yes | yes | yes | yes | no | no |
| workflow_capability_grant | no | no | yes | no | no | no |
| workflow_capability_revoke | no | no | yes | no | no | no |
`

func TestEveryToolIdentityAndDocumentation(t *testing.T) {
	kinds := []actor.Actor{
		{Identity: "uplink", AuthMethod: "cert"},
		{Identity: "uplink", AuthMethod: "cert", Scope: []string{"origin/team/repo"}},
		{Identity: "admin", AuthMethod: "cert", Admin: true},
		{Identity: "admin", AuthMethod: "cert", Admin: true, Scope: []string{"origin/team/repo"}},
		{Identity: "lane", AuthMethod: "cert", Scope: []string{":push", "origin/team/repo"}},
		{Identity: "metrics", AuthMethod: "cert", Scope: []string{"metrics"}},
	}
	rows := strings.Split(strings.TrimSpace(toolIdentityTable), "\n")[2:]
	definitions := apicontract.Definitions(apicontract.Bindings{})
	if len(rows) != len(definitions) {
		t.Fatalf("tool table has %d rows for %d tools", len(rows), len(definitions))
	}
	seen := map[string]bool{}
	for _, row := range rows {
		cells := strings.Split(row, " | ")
		if len(cells) != len(kinds)+1 {
			t.Fatalf("incomplete identity row: %s", row)
		}
		name := strings.TrimPrefix(cells[0], "| ")
		if seen[name] {
			t.Fatalf("duplicate tool row: %s", name)
		}
		seen[name] = true
		checkToolIdentityRow(t, name, cells[1:], kinds)
	}
	for _, definition := range definitions {
		if !seen[definition.Name] {
			t.Errorf("tool has no identity row: %s", definition.Name)
		}
	}
}

func checkToolIdentityRow(t *testing.T, name string, cells []string, kinds []actor.Actor) {
	t.Helper()
	access, ok := apicontract.Required(name)
	if !ok {
		t.Fatalf("unknown tool row: %s", name)
	}
	for i, kind := range kinds {
		cell := strings.TrimSuffix(cells[i], " |")
		want := cell == "yes"
		if cell != "yes" && cell != "no" {
			t.Fatalf("missing yes/no: %s %s", name, cell)
		}
		if got := access.Allows(kind); got != want {
			t.Errorf("%s identity %d: allowed %t, table %s", name, i, got, cell)
		}
		// Restricted scopes dominate an administrative flag too.
		if i >= 4 {
			kind.Admin = true
			if got := access.Allows(kind); got != want {
				t.Errorf("%s restricted admin identity %d: allowed %t, want %t", name, i, got, want)
			}
		}
	}
}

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
| Exec | yes | Own eligible hold; a later secret step needs push to the run's ref. |
| Resume | yes | Own eligible hold; a secret step, held or later, needs push to the run's ref. |
| Release | yes | Own branch run; release without rerun. |
| Cancel own run | yes | Own branch run; audit reason required. |
| Own events | yes | Own visible events only. |
| Renew | yes | Own live key; identity, scope and lifetime stay bounded. |
| Read issue of branch | no | Requires own live claim; branch name is insufficient. |
`
