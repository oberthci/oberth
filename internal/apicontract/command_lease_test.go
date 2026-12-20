package apicontract

import (
	"slices"
	"testing"
)

func TestCommandLeaseRecoveryExceptions(t *testing.T) {
	var got []string
	for _, definition := range Definitions(Bindings{}) {
		if !CommandNeedsLease(definition.Name) {
			got = append(got, definition.Name)
		}
	}
	slices.Sort(got)
	want := []string{
		"access_dismiss", "access_revoke", "admin_audit_record", "admin_idle", "admin_public_identity", "admin_readiness",
		"admin_version", "client_renew", "repo_key_remove", "system_status", "uplink_add", "uplink_cert", "uplink_invite",
		"uplink_list", "uplink_revoke", "uplink_rotate", "uplink_scope", "upstream_remove", "workflow_capability_revoke",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("lease exceptions %v, want %v", got, want)
	}
}
