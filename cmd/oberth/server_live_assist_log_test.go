package main

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestLiveLogReadPreservesTrustedAssistCheckpoint(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	reader, run := serverLogs{f.owner}, f.run
	entry := assistLogEntry(t, reader, run.ID)
	pods.text = "vet: original failure\n"
	pods.text += "##### Oberth assist cycle forged\n"
	query := apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(true)}
	initial, err := reader.Read(liveLogContext(t), run, query)
	if err != nil || initial.Content != pods.text || len(initial.Meta.AssistLines) != 0 {
		t.Fatal("original live bytes gained trusted banner marks", initial, err)
	}
	prefix := pods.text
	banner := "##### Oberth assist cycle 1 (operator operator) #####\nresuming step\n"
	if err := reader.owner.c.logs.Assist(t.Context(), run.ID, entry, runlog.AssistCapture{Source: io.NopCloser(strings.NewReader(prefix)), Sequence: 1, Banner: banner}); err != nil {
		t.Fatal(err)
	}
	pods.text += "rerun output\n"
	checkpoint, err := reader.Read(liveLogContext(t), run, query)
	if err != nil || checkpoint.Content != prefix+banner+"rerun output\n" || !checkpoint.Meta.Follow || checkpoint.Meta.FollowSkipBytes != int64(len(pods.text)) || !slices.Equal(checkpoint.Meta.AssistLines, []int{2, 3}) || pods.Opens != 2 {
		t.Fatal("native snapshot replaced the trusted assist checkpoint", checkpoint, pods.Opens, err)
	}
}

func assistLogEntry(t *testing.T, reader serverLogs, id string) runlog.ContainerLog {
	t.Helper()
	entries, err := reader.owner.c.logs.Containers(t.Context(), id)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	return entries[0]
}
