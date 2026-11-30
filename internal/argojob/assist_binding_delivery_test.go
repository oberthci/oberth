package argojob_test

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"testing"
)

func TestAssistPersistedPatchDelivery(t *testing.T) {
	p := restartPatch(t)
	r, err := p.live.config.Runs.Run(t.Context(), p.live.request.Binding.RunID)
	compositionOK(t, err)
	if r.Assistance.Patch.State != "sealed" || len(r.Assistance.Patch.Files) != 1 || r.Assistance.Patch.Files[0] != "fix" {
		t.Fatal("resume lost persisted main-source binding", r.Assistance.Patch)
	}
	stage, err := p.stage(t, p.executor)
	compositionOK(t, err)
	defer stage.Body.Close()
	gz, err := gzip.NewReader(stage.Body)
	compositionOK(t, err)
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	compositionOK(t, err)
	body, err := io.ReadAll(tr)
	compositionOK(t, err)
	if h.Name != "fix" || string(body) != "fixed\n" || p.live.dispatches != 1 {
		t.Fatal("later private Pod lost the persisted edit", h.Name, string(body), p.live.dispatches)
	}
}
