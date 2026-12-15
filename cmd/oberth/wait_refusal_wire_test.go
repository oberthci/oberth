package main

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestRunWaitWireContinuation(t *testing.T) {
	for _, mode := range []string{"wire", "wire-and-flag"} {
		t.Run(mode, func(t *testing.T) {
			seed, h := nativeRefusalStatus(t)
			synctest.Test(t, func(t *testing.T) {
				f := frozenRefusalStatus(t, seed)
				calls := &refusalWaitCalls{}
				app, out, diagnostic := fixtureCaller(t, countedRefusalBindings(t, f, calls), refusalCaller(f))
				app.config.Now = refusalNow
				q := apicontract.RunWaitArgs{ID: f.run.ID, Until: "held", TimeoutS: 3, AfterHolds: []string{"already:seen:1"}}
				args := []string{"run", "wait", "-"}
				if mode == "wire-and-flag" {
					q.AfterHolds = []string{waitHoldKey(h.HeldNotice)}
					args = append(args, "--after-holds", `["already:seen:1"]`)
				}
				raw, _ := json.Marshal(q)
				app.in = strings.NewReader(string(raw))
				start := refusalNow()
				code := app.run(t.Context(), args)
				want := `--after-holds '["already:seen:1","` + waitHoldKey(h.HeldNotice) + `"]'`
				if code != 0 || refusalNow().Sub(start) != 0 || !strings.Contains(out.String(), h.Reason) || !strings.Contains(out.String(), want) {
					t.Fatal("wire/flag continuation lost the requested hold or printed history", code, out.String(), diagnostic.String())
				}
				calls.require(t, 1, 1)
			})
		})
	}
}

func TestRunWaitWireContinuationFiltersKnownSibling(t *testing.T) {
	seed, pods, _ := newSiblingStatusFixture(t)
	seed.observe(t)
	rows, err := seed.observed.LiveHolds(t.Context(), seed.run)
	if err != nil || len(rows) != 1 {
		t.Fatal("initial native hold", rows, err)
	}
	q := apicontract.RunWaitArgs{ID: seed.run.ID, Until: "held", TimeoutS: 3, AfterHolds: []string{waitHoldKey(rows[0].HeldNotice)}}
	pods.other.Status.ContainerStatuses[0].Ready = true
	seed.config.Pods = &holdListReleasePods{siblingStatusPods: pods}
	observeReleaseSiblings(t, seed)
	synctest.Test(t, func(t *testing.T) {
		f := frozenRefusalStatus(t, seed)
		calls := &refusalWaitCalls{}
		app, out, diagnostic := fixtureCaller(t, countedRefusalBindings(t, f, calls), refusalCaller(f))
		app.config.Now = refusalNow
		raw, _ := json.Marshal(q)
		app.in = strings.NewReader(string(raw))
		start := refusalNow()
		if code := app.run(t.Context(), []string{"run", "wait", "-", "--json"}); code != 0 {
			t.Fatal(code, out.String(), diagnostic.String())
		}
		var result apicontract.WaitResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.TimedOut || refusalNow().Sub(start) != 0 || len(result.HeldNotices) != 1 || result.HeldNotices[0].NodeID != "other" {
			t.Fatal("wire continuation repeated the known sibling", result)
		}
		calls.require(t, 1, 1)
	})
}
