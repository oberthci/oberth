package apicontract

const (
	CommandLeaseHeader       = "Oberth-Command-Lease"
	CommandLeaseAgentHeader  = "Oberth-Command-Agent"
	CommandLeaseHostHeader   = "Oberth-Command-Host"
	CommandLeaseVendorHeader = "Oberth-Command-Vendor"
	CommandLeaseEndPath      = "/api/agent-command/end"
)

// AgentLeaseRequiredReason is also the only refusal text a channel notice repeats.
const AgentLeaseRequiredReason = "This request needs an agent lease."

// CommandNeedsLease classifies real tool declarations. Local commands and
// installation entry points keep their own dispatch and authority.
func CommandNeedsLease(name string) bool {
	switch name {
	case "system_status", "admin_version", "admin_public_identity", "admin_readiness", "admin_idle", "admin_audit_record",
		"client_renew", "uplink_add", "uplink_cert", "uplink_invite", "uplink_list", "uplink_revoke", "uplink_rotate", "uplink_scope",
		"access_revoke", "access_dismiss", "workflow_capability_revoke", "repo_key_remove", "upstream_remove":
		return false
	default:
		return true
	}
}
