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

func TestScheduleNotifyRequiresNonBuildFile(t *testing.T) {
	for _, file := range []string{"", ".oberth/build.yaml", ".oberth/nightly.yaml"} {
		for _, notify := range []string{"issueOnFailure: true", "outcome: {step: drive, parameter: night}"} {
			doc := "schedules:\n- name: nightly\n  cron: '0 2 * * *'\n  notify: {" + notify + "}\n"
			if file != "" {
				doc += "  file: " + file + "\n"
			}
			_, err := Parse([]byte(doc), Limits{}, instant())
			if (err == nil) != (file == ".oberth/nightly.yaml") {
				t.Errorf("file %q notify %q: %v", file, notify, err)
			}
		}
	}
	// An explicitly disabled notification carries no policy, as on the server.
	if _, err := Parse([]byte("schedules:\n- name: nightly\n  cron: '0 2 * * *'\n  notify: {issueOnFailure: false}\n"), Limits{}, instant()); err != nil {
		t.Fatal(err)
	}
}
