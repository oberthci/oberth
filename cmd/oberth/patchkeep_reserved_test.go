//go:build linux

package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestReservedSavedPatchSurvivesCollection(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunCancelled, "reserved")
	svc := f.service(t, true)
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	got, err := read(t.Context())
	if err != nil || !got.Available {
		t.Fatalf("before GC: available=%v err=%v", got.Available, err)
	}
	if err := svc.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc = f.service(t, true)
	read, err = svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	got, err = read(t.Context())
	if err != nil || !got.Available {
		t.Fatalf("saved reserved patch lost after GC/restart: available=%v err=%v", got.Available, err)
	}
}

func TestReservedSavedPatchExpires(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunCancelled, "reserved")
	svc := f.service(t, true)
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	f.timer.Step(48 * time.Hour)
	got, err := read(t.Context())
	if err == nil || got.Available {
		t.Fatalf("reserved patch readable after 48h: available=%v err=%v", got.Available, err)
	}
}
