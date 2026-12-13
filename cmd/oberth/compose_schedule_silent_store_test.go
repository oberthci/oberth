//go:build linux

package main

import (
	"encoding/pem"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	storefake "github.com/oberthci/oberth/internal/secretstore/fake"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestComposedScheduledChildWithSilentStoreIsRecorded(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	silent, calls := f.silentScheduledStore(t)
	f.prepareSecretCommit(t)
	doc := f.git.Git(t, f.git.Work, "show", "HEAD:.oberth/build.yaml")
	commit := f.prepareScheduledDocument(t, doc)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.putConditionalFixtures(t)
	parent := f.scheduledParent(t, commit)
	silent.Store(true)
	child := f.fireScheduledChild(t, parent, "902")
	run := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID == child.Name && r.Origin.WorkflowUID != "" })
	f.awaitConditionChildSpec(t, run)
	if calls.Load() != 0 {
		t.Fatal("scheduled child probed the silent store before acceptance", calls.Load())
	}
	f.assertSecretScheduleActive(t, commit)
}

func (f *composedFixture) silentScheduledStore(t *testing.T) (*atomic.Bool, *atomic.Uint32) {
	t.Helper()
	server := deliveryHTTPServer(t, &storefake.Store{Initialized: true})
	handler := server.Config.Handler
	silent, calls := new(atomic.Bool), new(atomic.Uint32)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !silent.Load() {
			handler.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	f.config.SecretStore.Address = server.URL
	f.config.SecretStore.Audience = "composed-store-audience"
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(f.config.Files.SecretStoreCA, ca, 0600); err != nil {
		t.Fatal(err)
	}
	return silent, calls
}
