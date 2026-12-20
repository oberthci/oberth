package gitport

const AgentLeaseChannel = "git-lease@oberthci.com"

const AgentLeaseRequired = "Git needs an agent lease. Run sh fetch-oberth --force."

// AgentLeaseRequest is display metadata. SSH authentication identifies the owner.
type AgentLeaseRequest struct{ Agent, Host, Vendor string }
