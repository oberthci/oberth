//go:build linux

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSavedPatchReadsAndLogNeverBuildSlowArchive(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	builds, slow := 0, true
	f.config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		builds++
		if slow {
			// Model a four-second export, longer than the three-second advice budget.
			select {
			case <-time.After(4 * time.Second):
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
		return f.o.assistPatchSource(ctx, b)
	}
	svc := f.service(t, true)
	synctest.Test(t, func(t *testing.T) {
		checkSavedPatchAdviceReads(t, svc, f.id)
		checkSavedPatchAdviceLog(t, svc, f.id)
		if builds != 0 {
			t.Errorf("advice started %d source builds", builds)
		}
	})
	// An explicit patch read still exports the real repository and applies cleanly.
	slow = false
	call, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	patch, err := call(t.Context())
	if err != nil || !patch.Available || builds != 1 {
		t.Fatal("explicit patch export", builds, patch, err)
	}
	path := filepath.Join(t.TempDir(), "review.patch")
	if err := os.WriteFile(path, []byte(patch.Patch), 0600); err != nil {
		t.Fatal(err)
	}
	f.git.Git(t, f.git.Work, "apply", path)
	content, err := os.ReadFile(filepath.Join(f.git.Work, patchChannelPath))
	if err != nil || !strings.Contains(string(content), patchChannelCanary) {
		t.Fatal("patch did not apply", err)
	}
}

func checkSavedPatchAdviceReads(t *testing.T, svc *service.Service, id string) {
	t.Helper()
	for range 20 {
		call, err := svc.PrepareRunGet(t.Context(), patchKeepCaller(), apicontract.RunGetArgs{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		record, err := call(t.Context())
		if err != nil || !strings.Contains(nextStepText(record.Next), "oberth run patch "+id) {
			t.Errorf("saved patch next step lost: %q, %v", record.Next, err)
		}
	}
}

func checkSavedPatchAdviceLog(t *testing.T, svc *service.Service, id string) {
	t.Helper()
	bindings := svc.Bindings()
	get, reads, pages := bindings.RunGet.Handler, 0, 0
	bindings.RunGet.Handler = apicontract.HandlerFunc[apicontract.RunGetArgs, apicontract.RunRecord](func(ctx context.Context, c apicontract.Caller, q apicontract.RunGetArgs) (apicontract.Call[apicontract.RunRecord], error) {
		reads++
		return get.Prepare(ctx, c, q)
	})
	// Real service/store/native patch restoration; finite log pages isolate paging.
	bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			pages++
			var offset int64
			if q.ByteOffset != nil {
				offset = *q.ByteOffset
			}
			return apicontract.LogResult{Content: "x", Meta: logcontract.Meta{NextByteOffset: offset + 1, HasMore: offset < 19}}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, bindings)
	if code := app.run(t.Context(), []string{"log", id}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	if !strings.Contains(out.String(), "oberth run patch "+id) || reads != 1 || pages < 20 {
		t.Errorf("log repeated run_get or lost next: run_get=%d pages=%d output=%q", reads, pages, out.String())
	}
	t.Logf("log: run_get=%d pages=%d", reads, pages)
}
