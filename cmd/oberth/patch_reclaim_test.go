//go:build linux

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSavedPatchPressureExplainsLossAndReleasesSource(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "checked")
	svc := f.service(t, false)
	// Prime the real executor cache before reclaiming its durable owner.
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	serverReadOK(t, err)
	if _, err := read(t.Context()); err != nil {
		t.Fatal(err)
	}
	head, err := f.o.c.store.AssistPatchHead(t.Context(), f.id)
	serverReadOK(t, err)
	rec, err := f.config.PatchStore.Load(t.Context(), f.id, head.AfterDigest)
	serverReadOK(t, err)
	for i := 1; i < 256; i++ {
		file, err := os.CreateTemp(f.dir, "occupied-")
		serverReadOK(t, err)
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	rec.Manifest.Run = "incoming-repair"
	if err := f.config.PatchStore.SaveRetaining(t.Context(), assistpatch.EmptyChain(), rec, func(ctx context.Context, id string) (time.Time, func(), error) {
		r, err := f.o.c.store.Run(ctx, id)
		if err != nil {
			return time.Time{}, nil, err
		}
		if terminalRun(r.Status) && r.FinishedAt != nil {
			return *r.FinishedAt, nil, nil
		}
		return time.Time{}, nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, restart := range []bool{false, true} {
		if restart {
			svc = f.service(t, true)
		}
		assertReclaimedPatchViews(t, f, svc)
	}
	f.assertSourceReleased(t)
}

func assertReclaimedPatchViews(t *testing.T, f *patchKeepFixture, svc *service.Service) {
	t.Helper()
	call, err := svc.PrepareRunGet(t.Context(), patchKeepCaller(), apicontract.RunGetArgs{ID: f.id})
	serverReadOK(t, err)
	got, err := call(t.Context())
	// Advice follows the recorded seal; the explicit read explains reclamation.
	if err != nil || !strings.Contains(nextStepText(got.Next), "oberth run patch "+f.id) {
		t.Fatal("run view lost recorded patch advice", got, err)
	}
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	serverReadOK(t, err)
	patch, err := read(t.Context())
	if err == nil || patch.Patch != "" || publicerr.Classify(err).Reason() != stateport.AssistPatchUnavailable {
		t.Fatal("patch read hides reclamation", patch, err)
	}
}
