package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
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
