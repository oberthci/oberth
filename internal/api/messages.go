package api

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

type message struct {
	code           publicerr.Code
	reason, remedy string
}

func (m message) err() *publicerr.Error { return m.caused(nil) }

func (m message) caused(cause error) *publicerr.Error {
	return publicerr.New(m.code, m.reason, m.remedy, cause)
}

// messages is the complete transport refusal catalogue, constructed per owner.
func messages() map[string]message {
	return map[string]message{
		"formCapability":     {publicerr.InvalidInput, "Form interaction is required.", "Use an interactive host with form support, or explicitly request the intended rerun."},
		"decision":           {publicerr.InvalidInput, "Run decision is stale or invalid.", "Read the exact resumed run and fix, then request a new decision if consent remains unresolved."},
		"decisionQuota":      {publicerr.Unavailable, "Run decision quota reached.", "Wait fifteen minutes for a decision to expire, then request it again."},
		"taskCapability":     {publicerr.InvalidInput, "Observation Tasks are required.", "Use a Tasks-capable host and rediscover, or use oberth run wait <run> and oberth log <run>."},
		"task":               {publicerr.InvalidInput, "Observation is unavailable or expired.", "Read the target's current state and attach a new observation."},
		"originConfig":       {publicerr.InvalidInput, "MCP browser origin is invalid.", "Configure the server's public HTTP or HTTPS URL."},
		"mcpMethod":          {publicerr.InvalidInput, "Only POST is supported for MCP.", "Use MCP 2026-07-28 through the pinned stdio bridge or CLI."},
		"origin":             {publicerr.Forbidden, "MCP browser origin is not allowed.", "Use a configured browser origin or the pinned stdio bridge."},
		"skill":              {publicerr.InvalidInput, "Skill or embedded file is unavailable.", "Rediscover skills/list, approve the current origin and manifest, then reload the skill."},
		"headers":            {publicerr.InvalidInput, "MCP 2026-07-28 headers do not match.", apicontract.MCPVersionRemedy},
		"version":            {publicerr.InvalidInput, "MCP 2026-07-28 is required.", apicontract.MCPVersionRemedy},
		"metadata":           {publicerr.InvalidInput, "MCP request metadata is invalid.", "Send protocolVersion and clientCapabilities in each request metadata object."},
		"bodySize":           {publicerr.InvalidInput, "Request body exceeds this route's byte limit.", "Send fewer arguments or a smaller input body."},
		"bodyRead":           {publicerr.InvalidInput, "Request body could not be read completely.", "Reconnect and resend the complete JSON body."},
		"invitation":         {publicerr.Forbidden, "Invitation redemption was refused.", "Check the invitation and local key material, or request a new invitation."},
		"deadline":           {publicerr.Unavailable, "Observation timed out.", "Read the current state before retrying the observation."},
		"cancelled":          {publicerr.Unavailable, "Request interrupted.", "Read the operation's current state when ready."},
		"actionTimeout":      {publicerr.Unavailable, "Action timed out; it may have completed.", "Inspect the read tool named in detail before repeating this action."},
		"input":              {publicerr.InvalidInput, "Invalid request arguments.", "Use the declared fields and limits for this operation."},
		"registry":           {publicerr.Invariant, "Tool registry is incomplete or inconsistent.", "Bind every declared tool once with its typed handler and classification."},
		"auth":               {publicerr.Forbidden, "Caller credentials are invalid.", "Reconnect with a current bearer or verified client certificate."},
		"authconfig":         {publicerr.Unavailable, "Authentication needs operator repair.", "Ask the operator to repair server authentication and store access before trying again."},
		"authbusy":           {publicerr.Unavailable, "Authentication is temporarily unavailable.", "Retry in one second."},
		"forbidden":          {publicerr.Forbidden, "This operation requires more authority.", "Use an identity authorized for this operation."},
		"unknown":            {publicerr.NotFound, "Tool or route is unknown.", "List the available tools or use a documented route."},
		"capacity":           {publicerr.InvalidInput, "Agent sizing is invalid.", "Set --source-concurrent-runs from 1 to 100, then restart the server."},
		"waitIdentity":       {publicerr.Unavailable, "Identity wait limit reached.", "Cancel this identity's unused HTTP wait; give each agent its own uplink identity."},
		"waitInstallation":   {publicerr.Unavailable, "Server wait limit reached.", "Close unused HTTP waits; give each agent its own uplink identity."},
		"nativeIdentity":     {publicerr.Unavailable, "Identity log stream limit reached.", "Close this identity's unused log stream; give each agent its own uplink identity."},
		"nativeInstallation": {publicerr.Unavailable, "Server log stream limit reached.", "Close unused log streams; give each agent its own uplink identity."},
		"restarting":         {publicerr.Unavailable, "Server is restarting.", "Reconnect and inspect durable state before repeating an action."},
		"internal":           {publicerr.Invariant, "Operation failed.", "Use the correlation reference to inspect server diagnostics."},

		"output": {publicerr.Unavailable, "Response exceeds its byte limit.", "Request a smaller page or a narrower log window."},
		"media":  {publicerr.InvalidInput, "This route requires a JSON body without query arguments.", "Send application/json with all arguments in its body."},
	}
}

func refusal(key string) *publicerr.Error {
	e := messages()[key].err()
	if key == "output" {
		e = e.WithOwner(publicerr.OwnerAuthor)
	}
	if key == "actionTimeout" {
		e.ID = "action-outcome-unknown"
	}
	return e
}
