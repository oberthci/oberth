package installer

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

// An omitted default follows the chart within the operator's selected cap.
func defaultAssistTTL(defaults, overrides map[string]any) {
	assist, _ := overrides["assist"].(map[string]any)
	if _, selected := assist["default_ttl_seconds"]; selected {
		return
	}
	shipped, _ := defaults["assist"].(map[string]any)
	raw, _ := json.Marshal(assist["ttl_seconds"])
	var cap int
	if json.Unmarshal(raw, &cap) == nil && cap > 0 && cap < number(shipped["default_ttl_seconds"]) {
		shipped["default_ttl_seconds"] = cap
	}
}

// Validate values before Helm turns schema failures into formatted text.
// Leave unsupported types to the chart's schema for field-specific diagnostics.
func validateAssistTTL(values map[string]any) error {
	raw, err := json.Marshal(values["assist"])
	if err != nil {
		return nil
	}
	var assist struct {
		TTL        *int64 `json:"ttl_seconds"`
		DefaultTTL *int64 `json:"default_ttl_seconds"`
	}
	if json.Unmarshal(raw, &assist) != nil {
		return nil
	}
	if assist.TTL != nil && !admissioncontract.ValidHoldTTL(*assist.TTL) {
		if *assist.TTL < 1 {
			return problem("assist-ttl-min", nil)
		}
		return problem("assist-ttl-max", nil)
	}
	if assist.DefaultTTL != nil {
		if *assist.DefaultTTL < 60 {
			return problem("assist-default-ttl-min", nil)
		}
		if !admissioncontract.ValidHoldTTL(*assist.DefaultTTL) {
			return problem("assist-ttl-max", nil)
		}
		if assist.TTL != nil && *assist.DefaultTTL > *assist.TTL {
			return problem("assist-ttl-order", nil)
		}
	}
	return nil
}
