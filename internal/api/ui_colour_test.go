package api_test

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func luminance(hex string) float64 {
	n, _ := strconv.ParseUint(hex, 16, 32)
	value := 0.0
	for index, weight := range []float64{0.2126, 0.7152, 0.0722} {
		channel := float64((n>>uint(16-index*8))&255) / 255
		if channel <= 0.04045 {
			channel /= 12.92
		} else {
			channel = math.Pow((channel+0.055)/1.055, 2.4)
		}
		value += channel * weight
	}
	return value
}

func contrast(first, second float64) float64 {
	return (math.Max(first, second) + 0.05) / (math.Min(first, second) + 0.05)
}

// palettes reads the two published stylesheet palette values.
func palettes(t *testing.T, css string) map[string][]string {
	t.Helper()
	colours := map[string][]string{}
	for _, pair := range regexp.MustCompile(`--([a-z0-9-]+): light-dark\(#([0-9a-f]{6}), #([0-9a-f]{6})\)`).FindAllStringSubmatch(css, -1) {
		colours[pair[1]] = []string{pair[2], pair[3]}
	}
	return colours
}
func TestUIColourTokens(t *testing.T) {
	_, _, css := uiSources(t)
	// Only the root token block: header controls have their own dark surface.
	root := css[:strings.Index(css, "\n}")]
	colours := palettes(t, root)
	for _, name := range []string{"fg", "muted", "accent", "passed", "failed", "running", "assist", "merged", "review"} {
		for _, background := range []string{"bg", "panel", "panel2", "strip"} {
			for theme := range 2 {
				if len(colours[name]) != 2 || len(colours[background]) != 2 {
					t.Fatalf("missing paired token %s or %s", name, background)
				}
				if got := contrast(luminance(colours[name][theme]), luminance(colours[background][theme])); got < 4.5 {
					t.Errorf("%s on %s theme %d: %.2f", name, background, theme, got)
				}
			}
		}
	}
	if colours["bg"][0] != "d0d2d7" || colours["panel"][0] != "fdfdfe" || colours["panel2"][1] != "282838" {
		t.Fatal("selected 1c/day and night surfaces changed")
	}
}
