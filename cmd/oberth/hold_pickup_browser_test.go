package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestBrowserUplinkHeldLog(t *testing.T) {
	for _, admin := range []bool{false, true} {
		t.Run(fmt.Sprint("admin=", admin), func(t *testing.T) {
			checkUplinkHeldLog(t, uplinkReader{fingerprint: "bearer:" + strings.Repeat("b", 64), admin: admin, pusher: true}, 0)
		})
	}
}

func TestSSHBoundAgentHeldLogWithBearer(t *testing.T) {
	checkUplinkHeldLog(t, uplinkReader{fingerprint: "SHA256:" + strings.Repeat("a", 43), pusher: true}, 0)
}

// Another identity's held log read is a look; it never opens the hold.
func TestSSHBoundOtherAgentHeldLogOnlyLooks(t *testing.T) {
	checkUplinkHeldLog(t, uplinkReader{fingerprint: "SHA256:" + strings.Repeat("c", 43)}, 0)
}

type uplinkReader struct {
	fingerprint   string
	admin, pusher bool
}

func checkUplinkHeldLog(t *testing.T, reader uplinkReader, want int) {
	t.Helper()
	f, pods, _ := heldLogReader(t)
	if f.run.Origin.AssistDefault {
		t.Fatal("fixture must use explicit assistance")
	}
	identity := "other-agent"
	if reader.pusher {
		identity = f.run.Origin.Actor
	}
	key := stateport.Key{Identity: identity, Fingerprint: reader.fingerprint, Kind: "agent", ParkOnPush: true, Admin: reader.admin, ExpiresAt: f.owner.c.clock.Now().Add(time.Hour)}
	svc, who := uplinkHoldReader(t, f, key)
	pickups := trackLogPickups(pods)
	read, err := svc.PrepareRunLogs(t.Context(), apicontract.Caller{Actor: who}, apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := read(liveLogContext(t))
	if err != nil || !strings.Contains(result.Content, "held failure tail") {
		t.Fatal("visible log lost", err)
	}
	history, err := f.owner.c.store.AssistHistory(t.Context(), f.run.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if *pickups != want || len(history.Cycles) != want || history.Count != int64(want) {
		t.Fatalf("native pickups=%d cycles=%d assist_count=%d; want %d", *pickups, len(history.Cycles), history.Count, want)
	}
	if want == 1 && history.Cycles[0].Actor != who.Identity {
		t.Fatal("agent pickup lost its authenticated actor")
	}
}

func uplinkHoldReader(t *testing.T, f *heldStatusFixture, key stateport.Key) (*service.Service, actor.Actor) {
	t.Helper()
	o, db := f.owner, f.owner.c.store
	// These are the persisted flags of no-SSH PrepareUplinkAdd, pinned by
	// TestBrowserUplinkEnrollmentPolicy against the real registration path.
	if err := db.RegisterIdentity(t.Context(), stateport.Action{Actor: "operator"}, stateport.IdentityRegistration{Key: key}); err != nil {
		t.Fatal(err)
	}
	authority := currentAuthority{o}
	who, err := authority.byFingerprint(t.Context(), key.Fingerprint, "bearer")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := authority.KeyPolicy(t.Context(), who)
	if err != nil || !policy.Agent {
		t.Fatal("production uplink policy must classify this binding as an agent", err)
	}
	svc, err := service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: o.cache,
		HoldStore: db, Holds: heldRuns{heldStatusNative{holdNative: o.native, fixture: f}}, Runs: db, Authority: authority, Catalog: db, Events: db,
		Git: o, Source: serviceSource{o.wiring, "refs/heads/main"}, Exec: o, Starter: o.wiring, Logs: serverLogs{o},
		Now: o.c.clock.Now, NewID: func() string { return "uplink-pickup" }, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) },
		OnError: func(err error) { t.Error("optional pickup", err) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc, who
}
