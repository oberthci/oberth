package nativebinding

import (
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

// Preparation supplies admitted repository facts that TransformInput does not carry.
type Preparation struct {
	Repository, File string
	RepositoryID     int64
	Ref              sourcecontract.Ref
	Trigger          string
	Release          bool
	Assist           bool
	// AssistOptional identifies a default offer, which may remain unarmed.
	AssistOptional bool
	HoldTTL        time.Duration
	HoldNoticeTTL  time.Duration
	HelperImage    string
}
