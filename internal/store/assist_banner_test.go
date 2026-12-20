package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistBannerBoundsScannedWork(t *testing.T) {
	s := testStore(t)
	rows, err := s.readers.QueryContext(t.Context(), `SELECT sql FROM sqlite_master WHERE type='index' AND tbl_name='audit' AND sql IS NOT NULL`)
	requireOK(t, err)
	var indexes strings.Builder
	for rows.Next() {
		var definition string
		requireOK(t, rows.Scan(&definition))
		indexes.WriteString(definition + ";\n")
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
	input, err := json.Marshal(map[string]any{"query": assistBannerSQL, "indexes": indexes.String(), "limit": stateport.MaxAssistLogAudits + 1})
	requireOK(t, err)
	command := exec.CommandContext(t.Context(), "python3", "-I", "testdata/assist_banner_scan.py")
	command.Stdin = strings.NewReader(string(input))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("banner scan-work repro: %v\n%s", err, output)
	}
	t.Log(string(output))
}

func TestAssistBannerUsesRecordedAudit(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv = []string{"sh", "-c", "repair --token private-value"}
	cycleWriteForTest(t, s, "operator", q)
	commandAuditID, commandDigest := assistExecAuditID(t, s, q), q.Audit("").ArgvSHA256
	checkpoint := q
	checkpoint.Argv, checkpoint.TimeoutS = nil, 0
	checkpoint.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Cycle.NativeUID, Generation: 1, Exit: new(7), ExecSHA256: q.Audit("").ArgvSHA256}
	cycleWriteForTest(t, s, "operator", checkpoint)
	checkpoint.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Cycle.NativeUID, Generation: 1, Patch: &model.AssistPatch{State: "sealed", Digest: strings.Repeat("a", 64), Files: []string{"stats.go"}}}
	cycleWriteForTest(t, s, "operator", checkpoint)
	q.Argv, q.TimeoutS = nil, 0
	q.Cycle.Operation = "resume"
	q.FailedExit = new(1)
	q.Note = stateport.AssistNote("reviewed\n" + strings.Repeat("界", 250))
	cycleWriteForTest(t, s, "resumer", q)
	cycle, banner, err := s.AssistBanner(t.Context(), q)
	if err != nil || cycle.Sequence != 1 {
		t.Fatal(cycle, err)
	}
	for _, text := range []string{"##### Oberth assist cycle 1 (operator operator) #####", "- failed: exit 1", fmt.Sprintf("- exec: [redacted; argc 3; audit %d", commandAuditID), "] -> exit 7", "- changed: 1 files; patch sha256 " + strings.Repeat("a", 64), "operator note: reviewed ", "resuming step\n"} {
		if !strings.Contains(banner, text) {
			t.Fatal("missing recorded detail", text, banner)
		}
	}
	if strings.HasPrefix(banner, "\n") || strings.Contains(banner, "private-value") || strings.Contains(banner, "repair") || strings.Contains(banner, commandDigest) || len(banner) > logcontract.MaxAssistBannerBytes {
		t.Fatal("unredacted or oversized banner", banner)
	}
	note := strings.Split(strings.Split(banner, "operator note: ")[1], "\n")[0]
	if len([]rune(note)) != 200 {
		t.Fatal("operator note not bounded", len([]rune(note)))
	}
}

func TestAssistBannerNamesResumeCommit(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	cycleWriteForTest(t, s, "operator", q)
	// The source has been staged and the banner is saved before dispatch.
	q.Cycle.FixSHA = strings.Repeat("b", 40)
	_, banner, err := s.AssistBanner(t.Context(), q)
	if err != nil || !strings.Contains(banner, "- resume commit: "+q.Cycle.FixSHA+"\n") || strings.Contains(banner, "patch sha256") {
		t.Fatalf("commit resume banner: %s (%v)", banner, err)
	}
}

func TestAssistBannerBoundsExecs(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	for i := 0; i < 40; i++ {
		cycleWriteForTest(t, s, "operator", q)
		checkpoint := q
		checkpoint.Argv, checkpoint.TimeoutS = nil, 0
		checkpoint.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Cycle.NativeUID, Generation: 1, Exit: new(0)}
		cycleWriteForTest(t, s, "operator", checkpoint)
	}
	cycle, banner, err := s.AssistBanner(t.Context(), q)
	if err != nil || cycle.Sequence != 1 || len(banner) > logcontract.MaxAssistBannerBytes || strings.Count(banner, "[redacted;") != 16 || !strings.Contains(banner, "additional audit entries omitted") {
		t.Fatal(banner, err)
	}
}

func TestAssistBannerMatchesOverlappingExecReceipts(t *testing.T) {
	s, r := assistFixture(t)
	first := cycleIntent(r, "build", 1)
	first.Argv = []string{"first"}
	cycleWriteForTest(t, s, "operator", first)
	second := first
	second.Argv = []string{"second"}
	cycleWriteForTest(t, s, "operator", second)
	for i, q := range []stateport.HoldAction{second, first} {
		receipt := q
		receipt.Argv, receipt.TimeoutS = nil, 0
		receipt.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Cycle.NativeUID, Generation: 1, Exit: new(6 + i), ExecSHA256: q.Audit("").ArgvSHA256}
		cycleWriteForTest(t, s, "operator", receipt)
	}
	cycle, banner, err := s.AssistBanner(t.Context(), first)
	if err != nil || cycle.Sequence != 1 {
		t.Fatal(err)
	}
	for i, q := range []stateport.HoldAction{first, second} {
		expected := fmt.Sprintf("audit %d] -> exit %d", assistExecAuditID(t, s, q), 7-i)
		if !strings.Contains(banner, expected) {
			t.Fatal("exec result assigned to a different command", expected, banner)
		}
	}
}

func TestAssistBannerAuditLookahead(t *testing.T) {
	for _, count := range []int{64, 65, 66} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, r := assistFixture(t)
			q := cycleIntent(r, "build", 1)
			cycleWriteForTest(t, s, "operator", q)
			receipt := q
			receipt.Argv = nil
			receipt.TimeoutS = 0
			receipt.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Cycle.NativeUID, Generation: 1, Exit: new(0)}
			for i := 1; i < count; i++ {
				cycleWriteForTest(t, s, "operator", receipt)
			}
			cycle, banner, err := s.AssistBanner(t.Context(), q)
			if err != nil || cycle.Sequence != 1 || strings.Contains(banner, "additional audit entries omitted") != (count > 65) {
				t.Fatal("audit truncation claim is inaccurate", count, cycle, banner, err)
			}
		})
	}
}

func TestAssistBannerExcludesOtherNativeIdentity(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	cycleWriteForTest(t, s, "operator", q)
	other := q
	other.Argv = nil
	other.Note = "different native workflow"
	other.Cycle = &stateport.AssistCycleChange{Operation: "resume", NativeUID: "replacement-native", Generation: 1}
	for range 66 {
		requireOK(t, s.change(t.Context(), mutation{"other", "run.assist", "run", r.ID, other.Audit("")}, func(*sql.Tx) error { return nil }))
	}
	_, banner, err := s.AssistBanner(t.Context(), q)
	requireOK(t, err)
	if strings.Contains(banner, "different native workflow") || strings.Contains(banner, "additional audit entries omitted") || !strings.Contains(banner, "[redacted;") {
		t.Fatal("banner mixed native identities", banner)
	}
}

func assistExecAuditID(t *testing.T, s *Store, q stateport.HoldAction) int64 {
	t.Helper()
	var id int64
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT id FROM audit WHERE resource_id=? AND action='run.assist' AND json_extract(details,'$.ArgvSHA256')=? AND json_extract(details,'$.Cycle.Operation')='exec' ORDER BY id LIMIT 1`, q.RunID, q.Audit("").ArgvSHA256).Scan(&id))
	return id
}

func TestAssistBannerOfferRowsDoNotConsumeWindow(t *testing.T) {
	for _, count := range []int{63, 64, 65, 66} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, r := assistFixture(t)
			q := cycleIntent(r, "build", 1)
			cycleWriteForTest(t, s, "operator", q)
			offer := offerIntent(r)
			cycleWriteForTest(t, s, "", offer)
			receipt := q
			receipt.Argv, receipt.TimeoutS = nil, 0
			receipt.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Cycle.NativeUID, Generation: 1, Exit: new(0), ExecSHA256: q.Audit("").ArgvSHA256}
			for i := 1; i < count; i++ {
				cycleWriteForTest(t, s, "operator", receipt)
			}
			offer.Cycle.Outcome = "expired"
			cycleWriteForTest(t, s, "", offer)
			_, banner, err := s.AssistBanner(t.Context(), q)
			requireOK(t, err)
			if strings.Contains(banner, "additional audit entries omitted") != (count > stateport.MaxAssistLogAudits) {
				t.Fatal("offer rows changed the audit truncation claim", count, banner)
			}
			if count <= stateport.MaxAssistLogAudits && !strings.Contains(banner, "-> exit 0") {
				t.Fatal("offer rows displaced the command or its receipt", count, banner)
			}
		})
	}
}

func TestAssistBannerUsesExactCycleIndex(t *testing.T) {
	s := testStore(t)
	plan := queryPlan(t, s, strings.ReplaceAll(assistBannerSQL, "?", "1"))
	if !strings.Contains(plan, "SEARCH audit USING INDEX assist_audit_cycle") || !strings.Contains(plan, "SEARCH audit USING INDEX assist_audit_failure") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatal("banner scans or sorts audit history", plan)
	}
}
