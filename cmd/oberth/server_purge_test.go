package main

import (
	"github.com/oberthci/oberth/internal/actor"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPurgeUnknownArchivePreservesRealBytes(t *testing.T) {
	reader, run := realServerLogReader(t)
	captureReaderContainers(t, reader, run)
	before, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID})
	if err != nil || before.Content == "" || before.Usage == nil {
		t.Fatal(before, err)
	}
	for range 2 {
		err := reader.PreparePurge(t.Context(), run, stateport.Action{})
		problem := publicerr.Classify(err)
		if problem.Code() != publicerr.Conflict || problem.Reason() != archiveCompletionUnknownReason {
			t.Fatal("unknown handoff admitted destructive intent", err)
		}
	}
	after, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID})
	checkRefusedPurgeBytes(t, before, after, err)
	_, err = reader.owner.c.store.PurgeReceipt(t.Context(), run.ID)
	if publicerr.Classify(err).Code() != publicerr.NotFound {
		t.Fatal("preparation wrote destructive intent", err)
	}
	checkArchiveRefusalMessages(t)
}

func checkRefusedPurgeBytes(t *testing.T, before, after apicontract.LogResult, err error) {
	t.Helper()
	if err != nil || after.Content != before.Content || after.Usage == nil || after.Usage.Body != before.Usage.Body || after.Usage.Index != before.Usage.Index {
		t.Fatal("refused purge changed body or index", after, err)
	}
}

func checkArchiveRefusalMessages(t *testing.T) {
	t.Helper()
	for _, message := range []struct {
		text  string
		limit int
	}{{archiveCompletionUnknownReason, 40}, {archiveCompletionUnknownRemedy, 120}} {
		if err := publicerr.CheckMessage(message.text, message.limit); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPurgeCommandCompletesTransferredArchive(t *testing.T) {
	f, receipts := archiveTransferFixtureFor(t, "18881888188818881888188818881888")
	logs := serverLogs{owner: f.o}
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
	query := apicontract.RunPurgeArgs{ID: f.run.ID, What: "logs", Reason: "retention"}
	before, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	steps, err := f.o.c.store.Steps(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	var completed time.Time
	changes := observeChanges(t, f.o.c.store)
	for i := range 2 {
		svc := failedMainLogService(t, logs)
		call, err := svc.PrepareRunPurge(t.Context(), caller, query)
		archiveTestOK(t, err)
		receipt, err := call(t.Context())
		archiveTestOK(t, err)
		if receipt.State != "logs purged" {
			t.Fatal("command did not expose durable completion", receipt)
		}
		checkCompletedPurgeCommand(t, f, receipts)
		get, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: f.run.ID})
		archiveTestOK(t, err)
		detail, err := get(t.Context())
		archiveTestOK(t, err)
		read, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: f.run.ID})
		archiveTestOK(t, err)
		result, err := read(t.Context())
		archiveTestOK(t, err)
		if i == 0 {
			state, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
			archiveTestOK(t, err)
			completed = state.CompletedAt
		}
		checkPurgeTime(t, completed, detail.LogUsage)
		checkPurgeTime(t, completed, result.Usage)
		archiveTestOK(t, svc.Shutdown(t.Context()))
		if i == 0 {
			select {
			case <-changes:
			default:
				t.Fatal("purge did not publish its committed change")
			}
			restartArchiveOwners(t, f)
		}
	}
	after, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	afterSteps, err := f.o.c.store.Steps(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(steps, afterSteps) {
		t.Fatal("command changed retained execution evidence")
	}
	rows, _, err := f.o.c.store.Audit(t.Context(), 0, 100)
	archiveTestOK(t, err)
	counts := map[string]int{}
	for _, row := range rows {
		counts[row.Action]++
	}
	if counts["logs.purge.begin"] != 1 || counts["logs.purge.finish"] != 1 {
		t.Fatal("command replay duplicated audit", counts)
	}
}

func checkPurgeTime(t *testing.T, completed time.Time, usage *logcontract.Usage) {
	t.Helper()
	if completed.IsZero() || usage == nil || !usage.PurgeCompleted || usage.PurgeTime == nil || !completed.Equal(*usage.PurgeTime) {
		t.Fatal("purge time must match the first acknowledgement", completed, usage)
	}
}

func checkCompletedPurgeCommand(t *testing.T, f deliveryFixture, receipts []runlog.InfrastructureReceipt) {
	t.Helper()
	state, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if !state.Completed || state.Snapshot == nil || state.Removal == nil || !state.Removal.DirectorySynced {
		t.Fatal("command acknowledged before durable removal", state)
	}
	assertTransferredFields(t, *state.Snapshot, receipts)
	for _, suffix := range []string{".log", ".index.json"} {
		if _, err := os.Lstat(filepath.Join(f.logDir, f.run.ID+suffix)); !os.IsNotExist(err) {
			t.Fatal("completed command retained owned name", err)
		}
	}
}

func TestPurgeHeadroomFailureLeavesFilesAndNoIntent(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	before := purgeRecoveryFiles(t, f)
	f.o.c.config.DatabaseFile = filepath.Join(t.TempDir(), "absent", "state.db")
	if err := (serverLogs{owner: f.o}).PreparePurge(t.Context(), f.run, stateport.Action{Actor: "operator", Reason: "retention"}); err == nil {
		t.Fatal("unavailable transfer headroom admitted intent")
	}
	state, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if state.Receipt != "" || before != purgeRecoveryFiles(t, f) {
		t.Fatal("headroom refusal changed files or intent")
	}
	archiveTestOK(t, f.o.c.logs.Append(t.Context(), f.run.ID, nil))
}
