package installer

import (
	"fmt"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestAssistImplicitDefaultRespectsCap(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		assist    map[string]any
		cap, hold int
		refuses   bool
	}{
		{"fresh defaults", nil, 1800, 1800, false},
		{"inherited cap", map[string]any{"ttl_seconds": float64(1200)}, 1200, 1200, false},
		{"chosen lower cap", map[string]any{"ttl_seconds": 600}, 600, 600, false},
		{"CLI lower cap", map[string]any{"ttl_seconds": int64(600)}, 600, 600, false},
		{"chosen higher cap", map[string]any{"ttl_seconds": 2400}, 2400, 1800, false},
		{"chosen default", map[string]any{"ttl_seconds": 1200, "default_ttl_seconds": 180}, 1200, 180, false},
		{"chosen invalid order", map[string]any{"ttl_seconds": 1200, "default_ttl_seconds": 1800}, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			overrides := map[string]any{}
			if tc.assist != nil {
				overrides["assist"] = tc.assist
			}
			_, resolved, err := preparedChart(ch, overrides, "oberth")
			if tc.refuses {
				if err == nil {
					t.Fatal("explicit invalid default was silently changed")
				}
				return
			}
			if err != nil {
				t.Fatal("omitted default exceeded the selected cap", err)
			}
			assist := resolved["assist"].(map[string]any)
			if fmt.Sprint(assist["ttl_seconds"]) != fmt.Sprint(tc.cap) || number(assist["default_ttl_seconds"]) != tc.hold {
				t.Fatal("lost cap or default", assist)
			}
		})
	}
}
