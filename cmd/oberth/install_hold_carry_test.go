package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/store"
)

// Signed installer releases and fake Kubernetes surround the real held-run
// store/service/executor. Only Argo and the surviving Pod helper are simulated.
func TestUpgradeCarriesHoldThroughStoreAndExecutorRestart(t *testing.T) {
	for _, claim := range []bool{false, true} {
		for _, action := range []string{"resume", "release"} {
			t.Run(fmt.Sprintf("claimed=%t/%s", claim, action), func(t *testing.T) { checkUpgradeCarry(t, claim, action) })
		}
	}
}

type carryFixture struct {
	*productionChain
	helper   *productionHelper
	deadline time.Time
	picked   bool
	gap      time.Duration
}

func newCarryFixture(t *testing.T) *carryFixture {
	t.Helper()
	chain, helper := productionHoldChain(t, false, "inline")
	c := &carryFixture{productionChain: chain, helper: helper}
	f := chain.status
	baseNow := f.owner.c.clock.Now
	f.now = func() time.Time { return baseNow().Add(c.gap) }
	f.owner.c.clock.Now, f.config.Now = f.now, f.now
	c.deadline = f.now().Add(5 * time.Minute)
	helper.ExecFunc = c.exec
	return c
}

func (c *carryFixture) exec(ctx context.Context, q argojob.ExecRequest) error {
	if q.Command[1] == "pickup" && !c.picked {
		c.picked = true
		c.deadline = c.status.now().Add(20 * time.Minute)
	}
	var frame bytes.Buffer
	reply := q
	reply.Err = &frame
	if err := c.helper.exec(ctx, reply); err != nil {
		return err
	}
	var value map[string]any
	if err := json.Unmarshal(bytes.TrimPrefix(frame.Bytes(), []byte("oberth-hold: ")), &value); err != nil {
		return err
	}
	value["open_by"] = c.deadline
	value["remaining_ms"] = c.deadline.Sub(c.status.now()).Milliseconds()
	value["clock_reason"] = "notice window"
	if c.picked {
		value["clock_reason"] = "assist window"
	}
	if q.Command[1] == "release" {
		value["t"] = "closed"
	}
	if _, err := fmt.Fprint(q.Err, "oberth-hold: "); err != nil {
		return err
	}
	return json.NewEncoder(q.Err).Encode(value)
}

func checkUpgradeCarry(t *testing.T, claim bool, action string) {
	t.Helper()
	c := newCarryFixture(t)
	f := c.status
	before := c.listAndWait(t, 1)
	if claim {
		c.run(t, 0, "run", "hold", "claim", f.run.ID, "--step", before.Step, "--hold-generation", "1", "--agent", "repair-lane", "--note", "checking inputs", "--json")
		f.observe(t)
		before = c.hold(t)
		if len(before.Participants) != 1 || before.Participants[0].Label != "repair-lane" || before.Participants[0].Actions["claimed"].IsZero() {
			t.Fatal("claim was not planted", before)
		}
	}
	_, remote, _ := installationTestRemote(t, f.svc.Bindings())
	install := signedMaintenanceFixture(t)
	m := install.session.maintenance(&installationSnapshot{remote: remote})
	m.ActiveRuns = func(context.Context, string) (int, error) { return 1, nil }
	plan, err := m.PlanUpgrade(t.Context(), releaseFromSignedFixture(t, install), install.session.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal("held upgrade review", err)
	}
	defer plan.Plan.Close()
	result, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Installed {
			c.restart(t)
		}
		return nil
	})
	if err != nil {
		t.Fatal("held upgrade apply", err)
	}
	var out bytes.Buffer
	if err = showInstallation(&out, result); err != nil || !strings.Contains(out.String(), "Carried live holds: 1.") || !strings.Contains(out.String(), installer.UpgradeHoldClockNotice) {
		t.Fatal("upgrade answer", out.String(), err)
	}
	after := c.listAndWait(t, 1)
	c.checkCarried(t, before, after)
	c.act(t, after, action)
}

func (c *carryFixture) restart(t *testing.T) {
	t.Helper()
	f := c.status
	if err := f.svc.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.owner.native.Shutdown()
	if view := f.published(); view != nil {
		view.Shutdown()
	}
	if err := f.owner.c.store.Close(); err != nil {
		t.Fatal(err)
	}
	// This invented interval tests absolute clocks, not deployment duration.
	c.gap += time.Minute
	db, err := store.Open(t.Context(), f.owner.c.config.DatabaseFile, store.DefaultOptions(f.now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f.owner.c.store = db
	f.config.Runs, f.config.Progress = db, db
	f.publish(nil)
	heldStatusForStore(t, f, f.run.ID, db)
	f.observe(t)
}

func (c *carryFixture) checkCarried(t *testing.T, before, after model.LiveHold) {
	t.Helper()
	if after.Identity() != before.Identity() || !after.OpenBy.Equal(before.OpenBy) || after.RemainingMS != before.RemainingMS-time.Minute.Milliseconds() || !after.Actionable {
		t.Fatal("restart changed hold identity or absolute window", before, after)
	}
	checkCarryParticipants(t, before, after)
	if c.helper.execs != 0 || c.helper.reruns != 0 || c.helper.Deletes != 0 {
		t.Fatal("upgrade acted on hold", c.helper)
	}
}

func checkCarryParticipants(t *testing.T, before, after model.LiveHold) {
	t.Helper()
	if len(after.Participants) != len(before.Participants) {
		t.Fatal("restart lost claim", before.Participants, after.Participants)
	}
	if len(before.Participants) > 0 {
		p := after.Participants[0]
		if p.Label != "repair-lane" || !p.Actions["claimed"].Equal(before.Participants[0].Actions["claimed"]) || p.Note != "checking inputs" {
			t.Fatal("restart lost agent claim", p)
		}
	}
}

func (c *carryFixture) act(t *testing.T, h model.LiveHold, action string) {
	t.Helper()
	f := c.status
	c.run(t, 0, "run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`, "--json")
	patch := c.readPatch(t, h.Step)
	if !strings.Contains(patch, "+fix 1") {
		t.Fatal("post-upgrade patch unavailable", patch)
	}
	if action == "release" {
		c.run(t, 0, "run", "hold", "release", "--id", f.run.ID, "--step", h.Step, "--category", "other", "--reason", "scenario complete")
		return
	}
	c.run(t, 0, "run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1")
	if c.helper.reruns != 1 {
		t.Fatal("resume not dispatched", c.helper.reruns)
	}
	h.State = "passed"
	h.Results = []model.HoldResult{{Generation: 1, Outcome: "passed", ExitCode: 0}}
	if err := f.svc.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != "passed" {
		t.Fatal("resume result lost", r.Assistance, err)
	}
}

func (c *carryFixture) hold(t *testing.T) model.LiveHold {
	t.Helper()
	var page apicontract.HoldPage
	if err := json.Unmarshal(c.run(t, 0, "run", "hold", "list", c.status.run.ID, "--json"), &page); err != nil || len(page.Holds) != 1 {
		t.Fatal("carried hold missing", page, err)
	}
	return page.Holds[0]
}

func releaseFromSignedFixture(t *testing.T, f signedMaintenance) installer.Release {
	t.Helper()
	flags := installationFlags("upgrade")
	if err := flags.Parse([]string{"--version", "v0.30.25", "--release-dir", f.target}); err != nil {
		t.Fatal(err)
	}
	release, err := installationRelease(t.Context(), installationRequest{name: "upgrade", flags: flags})
	if err != nil {
		t.Fatal(err)
	}
	return release
}
