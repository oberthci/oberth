package app_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestScheduleFileAdmission(t *testing.T) {
	for _, file := range []string{"", workflowpolicy.BuildFile, ".oberth/nightly.yaml"} {
		f := newFixture(t)
		s := f.new(t)
		r := request()
		r.ScheduleEntry, r.File = "nightly", file
		r.Notify.IssueOnFailure = file == ".oberth/nightly.yaml"
		p, err := s.PrepareSchedule(t.Context(), r)
		if err != nil {
			t.Fatal(file, err)
		}
		v := p.View()
		v.RunID = r.RunID
		child, err := s.PrepareScheduledChild(t.Context(), v, r.RepositoryID)
		if err != nil {
			t.Fatal(file, err)
		}
		want := file
		if want == "" {
			want = workflowpolicy.BuildFile
		}
		for _, observed := range []admissioncontract.PreparedView{v, child.View()} {
			if observed.Plan.Notify != r.Notify {
				t.Fatal("notification policy changed on child admission")
			}
			if observed.ScheduleFile() != file || observed.SelectedFile != want || observed.SourceReceipt.File != want {
				t.Fatal(file, observed.ScheduleFile(), observed.SelectedFile, observed.SourceReceipt.File)
			}
		}
	}
}

func TestScheduleRefusesReleaseAndInvalidFiles(t *testing.T) {
	for _, change := range []string{"default release", "routed release", "traversal", "missing"} {
		f := newFixture(t)
		update := receive().Updates[0]
		update.Request.File = ".oberth/walk.yaml"
		changeManualFile(f, &update, change)
		update.Request.ScheduleEntry = "nightly"
		p, err := f.new(t).PrepareSchedule(t.Context(), update.Request)
		if err == nil || p != nil {
			t.Fatal("schedule accepted", change)
		}
		if strings.Contains(change, "release") && !strings.Contains(err.Error(), "release files require an admin tag") {
			t.Fatal(change, err)
		}
	}
}
