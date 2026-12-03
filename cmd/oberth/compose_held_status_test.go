//go:build linux

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
)

// Exercise the real push defaulting, SQLite projections, native binding verifier,
// helper status protocol, service, MCP transport and CLI renderers together.
func TestComposedHeldStatusDefaultAndExplicitPush(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "default-no-assist-option", true: "explicit-assist=1"}[explicit], func(t *testing.T) {
			f := composeFixture(t, composeBinary(t))
			f.freshDataDirectory(t)
			f.prepareCommit(t)
			setHelperImage(t, f, "oberth.ci/oberth@sha256:"+strings.Repeat("b", 64))
			cancel, done := f.run(t)
			defer cancel()
			f.checkStarting(t, done)
			f.waitStarted(t, done)
			f.bindClient(t)
			options := []string{"-o", "oberth.run=1"}
			if explicit {
				options = append(options, "-o", "oberth.assist=1")
			}
			if output, err := f.pushResult(t, "refs/heads/held-status", options...); err != nil {
				t.Fatal("assist push refused", output, err)
			}
			run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
			requireArmedAssistOffer(t, run)
			if run.Origin.AssistDefault == explicit {
				t.Fatal("push lost its assist offer origin", run.Origin)
			}
			w := f.nativeWorkflow(t, run)
			config := argojob.Config{Runs: f.owners.c.store, Progress: f.owners.c.store, Workflows: &patchWorkflows{Workflows: argofake.Workflows{Object: w}}, Now: f.clock.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			configurePatchChannels(t, &config, w, f.clock.Now)
			owner := &serverOwners{c: f.owners.c, cache: f.owners.cache, wiring: f.owners.wiring, cluster: f.owners.cluster, settings: f.owners.settings}
			status := heldStatusFor(t, owner, config, run.ID)
			status.checkHeld(t)
		})
	}
}
