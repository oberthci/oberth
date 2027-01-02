package schedule

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestScheduleNotify(t *testing.T) {
	const base = "schedules:\n- name: demo-nightly\n  cron: '0 2 * * *'\n  file: .oberth/demo-nightly.yaml\n"
	for notify, want := range map[string]model.ScheduleNotify{
		"issueOnFailure: true":                                           {IssueOnFailure: true},
		"outcome: {step: drive, parameter: night}":                       {Step: "drive", Parameter: "night"},
		"issueOnFailure: true, outcome: {step: drive, parameter: night}": {IssueOnFailure: true, Step: "drive", Parameter: "night"},
	} {
		f, err := Parse([]byte(base+"  notify: {"+notify+"}\n"), Limits{}, instant())
		if err != nil || len(f.Entries) != 1 || f.Entries[0].Notify != want {
			t.Fatalf("%s: %v", notify, err)
		}
	}
	for _, bad := range []string{
		"typo: true", "issueOnFailure: maybe", "outcome: {step: drive, parameter: night, text: foo}",
		"outcome: {step: drive}", "outcome: {parameter: night}", "outcome: {}",
	} {
		if _, err := Parse([]byte(base+"  notify: {"+bad+"}\n"), Limits{}, instant()); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
