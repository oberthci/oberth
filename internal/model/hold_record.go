package model

import "time"

// HoldRefusal is a public audit observation, never command or native error text.
type HoldRefusal struct {
	HeldNotice
	Actor  string    `json:"actor"`
	Label  string    `json:"label,omitempty"`
	Host   string    `json:"host,omitempty"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// HoldRecord projects durable generation facts independently of a repair cycle.
type HoldRecord struct {
	HeldNotice
	// RefusalCount includes history older than the latest 128 Refusals.
	RefusalCount int           `json:"refusal_count,omitempty"`
	Refusals     []HoldRefusal `json:"refusals,omitempty"`
	ResumedBy    string        `json:"resumed_by,omitempty"`
	ResumedAt    *time.Time    `json:"resumed_at,omitempty"`
	// Dispatched: the resume went out, and no refusal or lost reply followed it.
	Dispatched          bool   `json:"-"`
	ClaimedBy           string `json:"-"`
	ReleaseCategory     string `json:"-"`
	ReleaseAcknowledged bool   `json:"-"`
	ReleaseReason       string `json:"-"`
	ExecCount           int    `json:"exec_count"`
}
