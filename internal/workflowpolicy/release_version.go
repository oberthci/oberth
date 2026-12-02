package workflowpolicy

import (
	"cmp"
	_ "embed"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

//go:embed release-version.pattern
var releaseVersionPattern string

var releaseVersion = regexp.MustCompile(strings.TrimSpace(releaseVersionPattern))

// IsReleaseVersion accepts the release version syntax shared with publication scripts.
func IsReleaseVersion(version string) bool { return releaseVersion.MatchString(version) }

// IsReleasePrerelease identifies a prerelease among valid release versions.
func IsReleasePrerelease(version string) bool { return strings.Contains(version, "-rc.") }

// CompareReleaseVersions orders valid releases by base version, then rc, stable,
// and packaging revision. Numeric suffixes compare without an integer size limit.
func CompareReleaseVersions(a, b string) int {
	baseA, kindA, numberA := releaseParts(a)
	baseB, kindB, numberB := releaseParts(b)
	if order := semver.Compare(baseA, baseB); order != 0 {
		return order
	}
	if order := cmp.Compare(kindA, kindB); order != 0 {
		return order
	}
	if order := cmp.Compare(len(numberA), len(numberB)); order != 0 {
		return order
	}
	return strings.Compare(numberA, numberB)
}

func releaseParts(version string) (string, int, string) {
	base, suffix, _ := strings.Cut(version, "-")
	switch {
	case strings.HasPrefix(suffix, "rc."):
		return base, -1, strings.TrimPrefix(suffix, "rc.")
	case strings.HasPrefix(suffix, "r"):
		return base, 1, strings.TrimPrefix(suffix, "r")
	default:
		return base, 0, ""
	}
}
