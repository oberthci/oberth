package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

type assistSourceStore = statefake.Runs
type assistSourceRuns struct {
	*assistSourceStore
	reads []string
}

func (s *assistSourceRuns) Run(ctx context.Context, id string) (stateport.Run, error) {
	s.reads = append(s.reads, id)
	return s.assistSourceStore.Run(ctx, id)
}
func TestAssistOverlayUsesCurrentSourceOwner(t *testing.T) {
	runs := &assistSourceRuns{assistSourceStore: statefake.NewRuns(func() time.Time { return time.Unix(100, 0) })}
	for _, id := range []string{"predecessor", "current"} {
		r := stateport.Run{Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
		r.ID = id
		runs.SeedRun(r)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	owner := &serverOwners{native: newTestExecutor(t, argojob.Config{Runs: runs, AssistSource: func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), map[string]int64{}, nil
	}})}
	r := sourcedelivery.Run{ID: "current", Locator: "predecessor", Admission: admissioncontract.PreparedView{RunID: "current"}, AssistRequested: true, UID: "native", PodUID: "pod"}
	binding := sourcecontract.Binding{Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}, Revision: sourcecontract.Revision{Commit: strings.Repeat("a", 40)}}
	stage, err := owner.assistSource(t.Context(), r, binding, sourcedelivery.Staged{Body: io.NopCloser(strings.NewReader("current source"))})
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Body.Close()
	manifest, err := assistpatch.DecodeManifest(stage.AssistManifest)
	if err != nil || manifest.Run != "current" || len(runs.reads) != 1 || runs.reads[0] != "current" {
		t.Fatal("source locator selected predecessor overlay", manifest, runs.reads, err)
	}
}
