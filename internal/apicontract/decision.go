package apicontract

import (
	"encoding/hex"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// RunNextArgs collects an unresolved decision, never execution authority.
type RunNextArgs struct {
	ID string `json:"id,omitempty" desc:"Select the passed resumed run whose exact fix needs a fresh full run decision." required:"true" sensitive:"false" position:"1"`
}

type RunDecision struct {
	RunID       string              `json:"run_id"`
	FixSHA      string              `json:"fix_sha"`
	ResumedFrom string              `json:"resumed_from"`
	Revision    int64               `json:"revision"`
	Decision    string              `json:"decision,omitempty"`
	NextCommand *stepmodel.NextStep `json:"next_command,omitempty"`
}

// ValidTarget bounds inert display data; it grants no domain authority.
func (v RunDecision) ValidTarget() bool {
	for _, pair := range []struct {
		value string
		size  int
	}{{v.RunID, 32}, {v.FixSHA, 40}, {v.ResumedFrom, 32}} {
		if len(pair.value) != pair.size {
			return false
		}
		if _, err := hex.DecodeString(pair.value); err != nil {
			return false
		}
	}
	return v.Revision > 0
}
