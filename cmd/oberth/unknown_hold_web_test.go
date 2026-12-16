package main

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"io"
	"testing"
)

func TestArmedLogStreamSuccessPreservesSource(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "held", true: "unknown"}[unknown], func(t *testing.T) {
			f, pods, caller := heldLogReader(t)
			if unknown {
				pods.ExecFunc = func(_ context.Context, _ argojob.ExecRequest) error { return io.ErrUnexpectedEOF }
				f.observe(t)
			}
			f.owner.service = f.svc
			source, err := (serverStreams{f.owner}).OpenLog(liveLogContext(t), caller, apicontract.ContainerArgs{ID: f.run.ID, NodeID: "node", Container: "main", Follow: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = source.Close() }()
			body := make([]byte, len(pods.text))
			if _, err := io.ReadFull(source, body); err != nil || string(body) != pods.text || !pods.options.Follow || pods.options.TailLines != nil || pods.options.LimitBytes != nil || pods.Opens != 1 {
				t.Fatal("native stream changed bytes or read options", string(body), pods.options, pods.Opens, err)
			}
		})
	}
}

func TestUnarmedLogStreamFailureUnchanged(t *testing.T) {
	reader, run, entry, svc := unassistedLogFixture(t)
	reader.owner.service = svc
	fault := errors.New("private workflow lookup failure")
	reader.owner.native = newTestExecutor(t, argojob.Config{Runs: reader.owner.c.store, Workflows: &argofake.Workflows{GetError: fault}})
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
	_, _, want := reader.owner.native.Find(t.Context(), run)
	source, got := serverStreams(reader).OpenLog(t.Context(), caller, apicontract.ContainerArgs{ID: run.ID, NodeID: entry.NodeID, Container: entry.Container, Follow: true})
	if source != nil || !errors.Is(got, fault) || publicerr.Classify(got).Reason() != publicerr.Classify(want).Reason() {
		t.Fatal("unarmed stream failure changed", source, got, want)
	}
}
