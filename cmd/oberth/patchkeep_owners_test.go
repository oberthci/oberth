//go:build linux

package main

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchKeepOwnerPageDoesNotRetainOtherEndedRuns(t *testing.T) {
	for _, mode := range []string{"no patch", "blocked", "reserved", "expired", "unfinished"} {
		t.Run(mode, func(t *testing.T) { checkPatchKeepNotOwner(t, mode) })
	}
}

func checkPatchKeepNotOwner(t *testing.T, mode string) {
	t.Helper()
	f := newPatchKeepFixture(t, stepmodel.RunPassed, mode)
	r, err := f.o.c.store.Run(t.Context(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.o.cache.Keep(t.Context(), r.ID, r.Admission.SourceBindings); err != nil {
		t.Fatal(err)
	}
	raw := openServerReads(t, f.o.c.config.DatabaseFile)
	defer raw.Close()
	if mode == "expired" {
		f.timer.Step(24 * time.Hour)
	}
	if mode == "unfinished" {
		if _, err := raw.ExecContext(t.Context(), `UPDATE runs SET summary=json_remove(summary,'$.finished_at') WHERE id=?`, f.id); err != nil {
			t.Fatal(err)
		}
	}

	page, err := f.o.liveOwners(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range page.Owners {
		if owner.ID == f.id {
			t.Fatal("ended run retained source", mode)
		}
	}
	f.assertSourceReleased(t)
}

func TestPatchKeepOwnerPagePagesOnlyCandidatesAtSixtyThousandRuns(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	raw := openServerReads(t, f.o.c.config.DatabaseFile)
	defer raw.Close()
	old := f.timer.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	_, err := raw.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<59998)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
 SELECT printf('owner-%05d',i),repo_id,ref,CASE WHEN i<=130 THEN 'running' ELSE 'passed' END,0,'{}',
 json_set(summary,'$.id',printf('owner-%05d',i),'$.status',CASE WHEN i<=130 THEN 'running' ELSE 'passed' END,'$.created_at',?,'$.finished_at',CASE WHEN i<=130 THEN NULL ELSE ? END),admission,0,1,0 FROM n CROSS JOIN runs WHERE runs.id=?`, old, old, f.id)
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.o.liveOwners(t.Context(), "")
	if err != nil || len(first.Owners) != 128 || first.Next == "" {
		t.Fatal("first owner page scanned history or lost candidates", len(first.Owners), first.Next, err)
	}
	second, err := f.o.liveOwners(t.Context(), first.Next)
	if err != nil || len(second.Owners) != 4 || second.Next != "" {
		t.Fatal("second owner page scanned history or lost candidates", len(second.Owners), second.Next, err)
	}
	f.assertOwnerIdentities(t, append(first.Owners, second.Owners...))
	if _, err := f.o.liveOwners(t.Context(), "invalid"); err == nil {
		t.Fatal("invalid cursor accepted")
	}
}

func setOpenPatchKeepMode(t *testing.T, f *patchKeepFixture, mode string) {
	t.Helper()
	var query string
	switch mode {
	case "no patch":
		query = `UPDATE assist_cycles SET patch_state='none',patch_digest='',patch_size=0,patch_files='[]',before_digest='',after_digest='' WHERE run_id=?`
	case "blocked":
		query = `UPDATE assist_cycles SET patch_state='blocked',patch_digest='',patch_size=0,patch_files='[]',before_digest='',after_digest='' WHERE run_id=?`
	case "reserved":
		query = `UPDATE assist_cycles SET actor='' WHERE run_id=?`
	default:
		return
	}
	raw := openServerReads(t, f.o.c.config.DatabaseFile)
	defer raw.Close()
	if _, err := raw.ExecContext(t.Context(), query, f.id); err != nil {
		t.Fatal(err)
	}
}

func (f *patchKeepFixture) assertOwnerIdentities(t *testing.T, owners []gitcache.Owner) {
	t.Helper()
	seen := map[string]bool{}
	for _, owner := range owners {
		if seen[owner.ID] {
			t.Fatal("duplicate owner", owner.ID)
		}
		seen[owner.ID] = true
	}
	if !seen[f.id] || !seen[f.run.ID] {
		t.Fatal("retained patch or existing active owner omitted", seen)
	}
}
