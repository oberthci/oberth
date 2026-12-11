package model

import "time"

// ResumeAvailability is bound to the observed native Workflow. Until already
// includes the native owner's safety margin, or is zero for no native expiry.
// Available and UID distinguish that known window from an unknown observation.
type ResumeAvailability struct {
	UID       string    `json:"uid"`
	Available bool      `json:"available"`
	Until     time.Time `json:"until"`
}

func (r ResumeAvailability) Allows(uid string, now time.Time) bool {
	return r.Available && uid != "" && r.UID == uid && (r.Until.IsZero() || !now.After(r.Until))
}
