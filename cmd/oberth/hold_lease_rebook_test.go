package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

// A lease can end between any two hold calls. The worker keeps its hold, each
// call runs once, and history names the lease that made it.
func TestHoldContinuesAfterBridgeLeaseEnds(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "root")
	f, helper := productionHoldChain(t, true, "inline")
	f.status.observe(t)
	call, _ := inlinePatchMCP(t, f)
	db := f.status.owner.c.store
	var page apicontract.HoldPage
	decodeInlineMCP(t, call("run_hold_list", apicontract.RunHoldListArgs{ID: f.status.run.ID}), &page)
	if len(page.Holds) != 1 || !page.Holds[0].Actionable {
		t.Fatal("no actionable hold")
	}
	h := page.Holds[0]

	endAgentLeases(t, db)
	call("run_hold_claim", apicontract.RunHoldClaimArgs{Agent: "worker", ID: f.status.run.ID, Step: h.Step, HoldGeneration: h.Generation})
	endAgentLeases(t, db)
	var result apicontract.ExecResult
	decodeInlineMCP(t, call("run_hold_exec", apicontract.RunHoldExecArgs{Agent: "worker", ID: f.status.run.ID, Step: h.Step, Argv: []string{"true"}}), &result)
	endAgentLeases(t, db)
	call("run_resume", apicontract.RunResumeArgs{Agent: "worker", ID: f.status.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})

	if result.ExitCode != 0 || helper.execs != 1 || helper.reruns != 1 || helper.Deletes != 0 {
		t.Fatalf("hold calls did not run once: exit %d, execs %d, reruns %d", result.ExitCode, helper.execs, helper.reruns)
	}
	assertHoldLeases(t, f)
}

// endAgentLeases moves the store past the lease lifetime, then removes the
// booking that moved it.
func endAgentLeases(t *testing.T, db *store.Store) {
	t.Helper()
	later := fake.NewClock().Now().Add(stateport.AgentLeaseTTL + time.Minute)
	sweep := stateport.AgentLease{ID: "sweep", TokenDigest: "sweep", Label: model.IssueSession{Owner: "sweep", Agent: "sweep"}, Action: model.AgentAction{At: later}}
	if ok, err := db.BookAgentLease(t.Context(), "sweep", sweep, ""); err != nil || !ok {
		t.Fatal("could not end the live leases", err)
	}
	sweep.Key = "sweep"
	if ok, err := db.EndAgentLease(t.Context(), sweep); err != nil || !ok {
		t.Fatal("could not remove the sweep booking", err)
	}
	if live, err := db.LiveAgentLeases(t.Context(), fake.NewClock().Now()); err != nil || len(live) != 0 {
		t.Fatal("a bridge lease is still live", err)
	}
}

func assertHoldLeases(t *testing.T, f *productionChain) {
	t.Helper()
	operations, leases := map[string]int{}, map[string]bool{}
	for _, row := range holdLeaseRows(t, f) {
		operations[row.operation]++
		leases[row.lease.ID] = true
		if row.lease.ID == "" || row.lease.Agent != "worker" {
			t.Errorf("%s lost the worker lease", row.operation)
		}
	}
	if operations["claim"] != 1 || operations["exec"] != 1 || operations["resume"] != 1 {
		t.Fatal("hold calls were not recorded once", operations)
	}
	if len(leases) != 3 {
		t.Fatalf("three bookings recorded %d lease IDs", len(leases))
	}
}

type holdLeaseRow struct {
	operation, actor string
	lease            model.AgentLeaseAttribution
}

// holdLeaseRows reads the run's claim, exec and resume history.
func holdLeaseRows(t *testing.T, f *productionChain) []holdLeaseRow {
	t.Helper()
	audit, err := f.status.owner.c.store.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var rows []holdLeaseRow
	for _, r := range audit {
		if r.Action != "run.assist" || r.ResourceID != f.status.run.ID {
			continue
		}
		var details struct {
			stateport.HoldAudit
			Lease model.AgentLeaseAttribution
		}
		if err := json.Unmarshal([]byte(r.Details), &details); err != nil {
			t.Fatal(err)
		}
		if details.Cycle == nil {
			continue
		}
		switch operation := details.Cycle.Operation; operation {
		case "claim", "exec", "resume":
			rows = append(rows, holdLeaseRow{operation, r.Actor, details.Lease})
		}
	}
	return rows
}
