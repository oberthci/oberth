package installer

import "encoding/json"

// Compare the existing operator choices, excluding generated release identities.
func completionChoices(values map[string]any) string {
	raw, _ := json.Marshal(struct {
		Values map[string]any
		Public Choices
	}{operatorValues(values), deployedChoices(Choices{}, values)})
	return string(raw)
}

// A completed same-version update with new settings uses the reviewed repair
// route, retaining the original source through both native chart changes.
func (m Maintenance) reapplyCompleted(p *Plan, r Record) (bool, error) {
	if completionChoices(p.request.Values) == completionChoices(p.history.Choices.Values) && !p.choices.ClearSourcePins && len(p.choices.SourcePins) == 0 {
		return false, nil
	}
	saved, err := m.readRecord()
	if err != nil {
		return false, err
	}
	if saved.ID() != r.ID() {
		return false, problem("target", nil)
	}
	if saved.State != "completed" {
		return false, nil
	}
	if r.Options.Schema != r.TargetSchema {
		return false, described("repair-schema", nil, "To change settings, use oberth install with the current release; keep this recovery record.")
	}
	return true, nil
}
