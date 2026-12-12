package api_test

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func skewWireStats() model.AssistStats {
	c := model.AssistStatsCounts{SupersededWhileHeld: 1, HoldsPickedUp: 6, HoldsNotPickedUp: 4, CancelledWhileHeld: 2, ExpiredHolds: 3, NotPickedUpReasons: []model.AssistReasonCount{{Reason: "expired", Count: 2}, {Reason: "run cancelled", Count: 2}}, RunCount: 4, ExecSessions: 12, HoldsOffered: 10, Resumes: 4, MedianExecSessionsPerRun: new(1.0), MedianHoldsOfferedPerRun: new(.5), MedianResumesPerRun: new(.5), SkewNote: "one run exceeds 25% of activity", TopExecRuns: []model.AssistRunContribution{{ID: "exec-run", Repo: "origin/team/a", Count: 10, SharePercent: 83.333}}, TopHoldRuns: []model.AssistRunContribution{{ID: "hold-run", Repo: "origin/team/b", Count: 9, SharePercent: 90}}}
	return model.AssistStats{Totals: c, Repositories: []model.AssistRepoStats{{Repo: "origin/team/a", AssistStatsCounts: c}, {Repo: "origin/team/b", AssistStatsCounts: c}}}
}

func TestHoldStatsSkewHTTPAndMCP(t *testing.T) {
	want := skewWireStats()
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: want}}
	})
	web := request(f, "GET", "/api/runs/hold-stats?since=7d", nil)
	mcp := rpc(f, "run_hold_stats", map[string]any{"since": "7d"})
	assertSuccess(t, web)
	assertSuccess(t, mcp)
	var reply struct {
		Result struct {
			StructuredContent json.RawMessage
			Content           []struct{ Text string }
		}
	}
	if err := json.Unmarshal(mcp.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{web.Body.Bytes(), reply.Result.StructuredContent, []byte(reply.Result.Content[0].Text)} {
		var got model.AssistStats
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("wire lost stats summaries", string(raw))
		}
	}
}

func TestUIHoldStatsSummaryAndCoverage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/status.js").Body.String()
	app := uiRequest(f, "/assets/app.js").Body.String()
	source = app[strings.Index(app, "function duration("):strings.Index(app, "function clock(")] + source
	raw, err := json.Marshal(skewWireStats())
	if err != nil {
		t.Fatal(err)
	}
	script := `const window={};
 const time=value=>value;
 const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null)});
 const text=node=>typeof node==='object'?node.children.map(text).join(' '):String(node);
 const nodes=node=>typeof node==='object'?[node,...node.children.flatMap(nodes)]:[];
 const stats=` + string(raw) + `;
 function assert(ok,message){if(!ok)throw Error(message)}
 ` + source + `
 stats.totals.top_exec_runs.push({...stats.totals.top_exec_runs[0],id:'exec-two'});
 stats.totals.top_hold_runs.push({...stats.totals.top_hold_runs[0],id:'hold-two'});
 const panel=h('div',{},...holdStatsRows(stats)),rows=nodes(panel).filter(n=>String(n.attrs.class||'').split(' ').includes('setting-row'));
 assert(rows.length===113&&rows.every(n=>!/[\r\n]/.test(text(n))),'stats rows must remain on one line');
 for(const label of ['Top exec runs (up to 5)','Top hold runs (up to 5)'])assert(rows.filter(n=>text(n.children[0])===label).length===1,'stats heading must appear once: '+label);
 const words=holdStatsRows(stats).map(text).join(' ');
 for(const value of ['Of cancelled: superseded 1','Holds picked up 6','Holds not picked up 4','Expired holds 3','Cancelled while held 2','one run exceeds 25% of activity','Not picked up reasons','expired 2','run cancelled 2','Exec sessions 12','Median execs/run 1','Holds offered 10','Median holds/run 0.5','Resumes 4','Median resumes/run 0.5','origin/team/a','origin/team/b','exec-run','hold-run','83.3%','90.0%','Median unassisted run unknown'])assert(words.includes(value),'missing stats row: '+value+' '+words);
 assert(rows.every(row=>!row.children[1].attrs.title),'stats values repeat visible facts in hover titles');
 for(const [index,row] of rows.entries())if(nodes(row).some(node=>node.tag==='a'))assert(rows[index+1].attrs.class.includes('stats-sub')&&rows[index+1].children[0].attrs.class==='stats-repo'&&text(rows[index+1].children[0]).startsWith('origin/team/'),'top run repository must follow its run');
 stats.partial=true;stats.partial_reason='time budget reached';stats.covered_sequence=42;
 const partial=holdStatsRows(stats).map(text).join(' ');assert(partial.includes('partial: time budget reached')&&partial.includes('42'),'partial coverage missing');
 stats.totals.top_exec_runs=[];stats.totals.top_hold_runs=[];
 const empty=nodes(h('div',{},...holdStatsRows(stats))).filter(n=>String(n.attrs.class||'').split(' ').includes('setting-row'));
 for(const label of ['Top exec runs (up to 5)','Top hold runs (up to 5)'])assert(empty.filter(n=>text(n.children[0])===label&&text(n.children[1])==='none').length===1,'empty stats heading missing: '+label);
 `
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

func TestUIHoldVelocityReasons(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/status.js").Body.String()
	app := uiRequest(f, "/assets/app.js").Body.String()
	source = app[strings.Index(app, "function duration("):strings.Index(app, "function clock(")] + source
	script := `const window={}, time=v=>v, h=(tag,attrs,...children)=>({children:children.flat().filter(x=>x!=null)}); const text=n=>typeof n==='object'?n.children.map(text).join(' '):String(n);` + source + `
 const stats={totals:{run_count:4,failed_steps:7,assisted_failed_runs:3,resumed_failed_runs:1,resumed_unknown_runs:1,failed_steps_without_recorded_hold:1,released_holds:2,patches_captured:3,resumed_passed_runs:2,reruns_avoided:4,median_run_minutes:6,not_offered_reasons:[{reason:'reads a secret',count:3}],refusals:[{reason:'hold changed',count:5}],abandon_reasons:[{reason:'other: source change',count:1}]},repositories:[],claims:{live_by_source:{push:1,run:2,explicit:3},ended_unrenewed_24h:4}};
 const words=holdStatsRows(stats).map(text).join(' ');
 for(const want of ['Runs with failed steps 3','Failed after resume 1','Resume outcome unknown 1','Hold offer unknown 1','Released holds 2','Patches captured 3','Run duration medians use completed unassisted runs.','Failed steps 7','Fixed runs 2','Reruns avoided 4','Median unassisted run 6m 0s','reads a secret 3','hold changed 5','other: source change 1','Live push claims 1','Live run claims 2','Live explicit claims 3','Unrenewed claims (24h) 4'])if(!words.includes(want))throw Error('missing '+want+' '+words);`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
