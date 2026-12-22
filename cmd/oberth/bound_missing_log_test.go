package main

import (
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
)

func TestBoundMissingWorkflowStreamRetainsBytes(t *testing.T) {
	reader, run, _ := retryLogReader(t, false)
	reader.owner.service = failedMainLogService(t, reader)
	native := &argofake.Workflows{}
	reader.owner.native = newTestExecutor(t, argojob.Config{Runs: reader.owner.c.store, Workflows: native})
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
	source, err := serverStreams(reader).OpenLog(t.Context(), caller, apicontract.ContainerArgs{ID: run.ID, NodeID: "one", Container: "main"})
	if err != nil {
		t.Fatal("bound absence blocked retained stream", err)
	}
	defer source.Close()
	body, err := io.ReadAll(source)
	if err != nil || string(body) != "first attempt failed\n" || native.Gets != 1 || native.Posts != 0 {
		t.Fatal("retained stream changed bytes or re-created Workflow", string(body), err, native.Gets, native.Posts)
	}
}
