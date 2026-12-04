package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestFreshAssistDeliveryFailuresPreserveSource(t *testing.T) {
	for _, tc := range []struct {
		name, reason, cause string
		prepare             func(*patchFixture, *AssistDelivery)
		refused             bool
	}{
		{"missing Pod", "assist Pod identity missing", "", func(_ *patchFixture, d *AssistDelivery) { d.PodUID = "" }, false},
		{"no source reader", "assist policy read failed", "", func(f *patchFixture, _ *AssistDelivery) { f.e.config.AssistSource = nil }, false},
		{"source read failed", "assist policy read failed", "source object read failed", func(f *patchFixture, _ *AssistDelivery) {
			f.e.config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
				return nil, nil, errors.New("source object read failed")
			}
		}, false},
		{"invalid archive", "assist policy read failed", "unexpected EOF", func(f *patchFixture, _ *AssistDelivery) {
			f.e.config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
				return io.NopCloser(strings.NewReader("bad")), map[string]int64{}, nil
			}
		}, false},
		{"ignore file too large", "assist policy read failed", "patch file type unsupported", func(f *patchFixture, _ *AssistDelivery) {
			f.base = patchArchive(t, map[string]string{".gitignore": strings.Repeat("x", assistpatch.MaxFile+1)})
		}, false},
		{"manifest too large", "assist manifest encode failed", "assist manifest too large", largeFreshManifest, false},
		{"request changed", "assist request changed", "", func(f *patchFixture, _ *AssistDelivery) {
			r, _ := f.runs.Run(t.Context(), "patch-run")
			r.Origin.AssistRequested = false
			f.runs.SeedRun(r)
		}, true},
		{"blocked chain", "assist patch recovery failed", "", func(f *patchFixture, _ *AssistDelivery) {
			r, _ := f.runs.Run(t.Context(), "patch-run")
			r.Assistance.Cycles = []model.AssistCycle{{Patch: model.AssistPatch{State: "blocked"}}}
			r.Assistance.Patch = model.AssistPatch{State: "blocked"}
			f.runs.SeedRun(r)
		}, true},
		{"run read failed", "assist run read failed", "database read failed", func(f *patchFixture, _ *AssistDelivery) {
			f.runs.Before = func(string, bool) error { return errors.New("database read failed") }
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchFixture(t)
			var diagnostics bytes.Buffer
			f.e.config.Logger = slog.New(slog.NewJSONHandler(&diagnostics, nil))
			d := AssistDelivery{RunID: "patch-run", Namespace: "runs", Workflow: "workflow", UID: "native", PodUID: "pod", AssistRequested: true}
			tc.prepare(f, &d)
			body := io.NopCloser(strings.NewReader("sealed source canary"))
			defer body.Close()
			stage, err := f.e.AssistStage(t.Context(), d, f.b, body)
			if (err != nil) != tc.refused || stage.Body != body || stage.ByteDelta != 0 || len(stage.Manifest) != 0 {
				t.Fatal("unpatched delivery changed source or hid a required refusal", stage, err)
			}
			checkAssistDeliveryWarning(t, diagnostics.Bytes(), assistDeliveryDiagnostic{RunID: d.RunID, Reason: tc.reason, Cause: tc.cause})
		})
	}
}

type assistDeliveryDiagnostic struct {
	Level  string `json:"level"`
	RunID  string `json:"run_id"`
	Reason string `json:"reason"`
	Cause  string `json:"cause"`
}

func checkAssistDeliveryWarning(t *testing.T, raw []byte, want assistDeliveryDiagnostic) {
	t.Helper()
	var warning assistDeliveryDiagnostic
	if err := json.Unmarshal(raw, &warning); err != nil {
		t.Fatal("expected exactly one diagnostic", string(raw), err)
	}
	if warning.Level != "WARN" || warning.RunID != want.RunID || warning.Reason != want.Reason || len([]rune(warning.Reason)) > 40 || !strings.Contains(warning.Cause, want.Cause) || bytes.Contains(raw, []byte("sealed source canary")) {
		t.Fatal("warning lost run, reason or cause", warning)
	}
}

func largeFreshManifest(f *patchFixture, _ *AssistDelivery) {
	f.e.config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		tree := map[string]int64{}
		for i := range 2000 {
			tree[fmt.Sprintf("%s-%d", strings.Repeat("a", 64), i)] = 0100644
		}
		return io.NopCloser(bytes.NewReader(f.base)), tree, nil
	}
}

func TestFreshAssistDeliveryDoesNotUseCachedPatch(t *testing.T) {
	f := newPatchFixture(t)
	err := f.e.patches.With(t.Context(), "patch-run", func(s *assistpatch.State, _ bool) error {
		s.Overlay["a"] = assistpatch.File{Data: []byte("unaccepted patch")}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	body, manifest := f.deliver(t, "fresh")
	m, err := assistpatch.DecodeManifest(manifest)
	if err != nil || len(m.Files) != 0 || m.Patch != "" || !bytes.Equal(body, f.base) {
		t.Fatal("cached bytes overrode the durable empty patch", m, err)
	}
}
