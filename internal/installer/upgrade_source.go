package installer

import "golang.org/x/mod/semver"

func checkUpgradeSource(p *Plan, repair *Record) error {
	source := p.history.baseline()
	source.Values = p.history.Choices.Values
	if repair != nil {
		source = repair.Source
	}
	if settingText(source.Values, "secretStore", "bundled") == "on" && semver.IsValid(source.Version) && semver.Compare(source.Version, "v0.30.21") <= 0 {
		return problem("upgrade-source-old", nil)
	}
	return nil
}
