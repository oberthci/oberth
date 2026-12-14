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
func palettes(t *testing.T, css string) (map[string][]string, int) {
	t.Helper()
	colours := map[string][]string{}
	for _, pair := range regexp.MustCompile(`--([a-z]+): light-dark\(#([0-9a-f]{6}), #([0-9a-f]{6})\)`).FindAllStringSubmatch(css, -1) {
		colours[pair[1]] = []string{pair[2], pair[3]}
	}
	return colours, 2
}
func TestUIColourTokens(t *testing.T) {
	_, _, css := uiSources(t)
	colours, found := palettes(t, css)
	const themes = 2 // light, dark
	// Surfaces that only the light theme has, with the text colours drawn on them.
	light := map[string][]string{"eff2f5": {"fg", "muted"}, "dafbe1": {"passed"}, "ffebe9": {"failed"}, "fff8c5": {"running"}, "ddf4ff": {"accent"}}
	if len(colours) != 10 || found != themes || len(regexp.MustCompile(`#[0-9a-f]{6}`).FindAllString(css, -1)) != 10*themes+7+len(light) {
		t.Fatal("colour outside paired tokens")
	}
	for surface, names := range light {
		if !strings.Contains(css, "#"+surface) {
			t.Errorf("light surface #%s is not in the stylesheet", surface)
		}
		for _, name := range names {
			if got := contrast(luminance(colours[name][0]), luminance(surface)); got < 4.5 {
				t.Errorf("%s on light surface #%s: %.2f", name, surface, got)
			}
		}
	}
	for _, name := range []string{"fg", "muted", "accent", "passed", "failed", "running", "assist"} {
		for _, background := range []string{"bg", "panel"} {
			for theme := range themes {
				if got := contrast(luminance(colours[name][theme]), luminance(colours[background][theme])); got < 4.5 {
					t.Errorf("%s on %s theme %d: %.2f", name, background, theme, got)
				}
			}
		}
	}
}
