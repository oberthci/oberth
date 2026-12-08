package api_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func skewWireStats() model.AssistStats {
	c := model.AssistStatsCounts{RunCount: 4, ExecSessions: 12, HoldsOffered: 10, Resumes: 4, MedianExecSessionsPerRun: new(1.0), MedianHoldsOfferedPerRun: new(.5), MedianResumesPerRun: new(.5), SkewNote: "one run exceeds 25% of activity", TopExecRuns: []model.AssistRunContribution{{ID: "exec-run", Repo: "origin/team/a", Count: 10, SharePercent: 83.333}}, TopHoldRuns: []model.AssistRunContribution{{ID: "hold-run", Repo: "origin/team/b", Count: 9, SharePercent: 90}}}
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
		if got.Totals.RunCount != 4 || got.Totals.MedianExecSessionsPerRun == nil || *got.Totals.MedianExecSessionsPerRun != 1 || got.Totals.SkewNote == "" || len(got.Totals.TopHoldRuns) != 1 || len(got.Totals.TopExecRuns) != 1 || got.Totals.TopExecRuns[0].ID != "exec-run" || len(got.Repositories) != 2 {
			t.Fatal("wire lost stats summaries", string(raw))
		}
	}
}

func TestUIHoldStatsSummaryAndReadScope(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/status.js").Body.String()
	app := uiRequest(f, "/assets/app.js").Body.String()
	if !strings.Contains(app, "main.append(holdStatsPanel(view))") {
		t.Fatal("stats disclosure not reachable on Status")
	}
	raw, err := json.Marshal(skewWireStats())
	if err != nil {
		t.Fatal(err)
	}
	script := `const window={},requests=[],errors=[];
 const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null),append(...nodes){this.children.push(...nodes.flat())},replaceChildren(...nodes){this.children=nodes.flat()},open:false});
 const button=(label,click)=>h('button',{onclick:click},label),showError=(e)=>errors.push(e);
 const view={controller:{signal:{aborted:false}}},stats=` + string(raw) + `;
 let call=async(name,args,signal)=>{requests.push({name,args,signal});return stats};
 const text=node=>typeof node==='object'?node.children.map(text).join(' '):String(node);
 const nodes=node=>typeof node==='object'?[node,...node.children.flatMap(nodes)]:[];
 function assert(ok,message){if(!ok)throw Error(message)}
 ` + source + `
 (async()=>{
 stats.totals.top_exec_runs.push({...stats.totals.top_exec_runs[0],id:'exec-two'});
 stats.totals.top_hold_runs.push({...stats.totals.top_hold_runs[0],id:'hold-two'});
 const panel=holdStatsPanel(view);
 assert(requests.length===0,'collapsed disclosure read stats');
 panel.open=true;await panel.attrs.ontoggle();
 assert(requests.length===1&&requests[0].name==='run_hold_stats'&&requests[0].args.since==='24h'&&requests[0].signal===view.controller.signal,'read-only stats call/window missing');
 const words=text(panel);
 for(const value of ['one run exceeds 25% of activity','12 total; 1 median/run','10 total; 0.5 median/run','4 total; 0.5 median/run','origin/team/a','origin/team/b','exec-run','hold-run','83.3%','90.0%','unknown total; unknown median','All authorized repositories'])assert(words.includes(value),'missing stats row: '+value+' '+words);
 const rows=nodes(panel).filter(n=>n.attrs.class==='setting-row');
 assert(rows.length>=10&&rows.every(n=>!/[\r\n]/.test(text(n))),'stats rows must remain on one line');
 for(const label of ['Top exec runs (up to 5)','Top hold runs (up to 5)'])assert(rows.filter(n=>text(n.children[0])===label).length===1,'stats heading must appear once: '+label);
 const select=nodes(panel).find(n=>n.tag==='select');select.value='7d';await select.attrs.onchange();
 assert(requests.length===2&&requests[1].args.since==='7d','window change not read');
 await panel.attrs.ontoggle();assert(requests.length===2,'toggle reread loaded stats');
 const reload=nodes(panel).find(n=>n.tag==='button');await reload.attrs.onclick();assert(requests.length===3,'reload must reread');
 stats.partial=true;stats.partial_reason='time budget reached';stats.covered_sequence=42;
 await reload.attrs.onclick();assert(text(panel).includes('partial: time budget reached')&&text(panel).includes('42'),'partial coverage missing');
 stats.totals.top_exec_runs=[];stats.totals.top_hold_runs=[];await reload.attrs.onclick();
 const empty=nodes(panel).filter(n=>n.attrs.class==='setting-row');
 for(const label of ['Top exec runs (up to 5)','Top hold runs (up to 5)'])assert(empty.filter(n=>text(n.children[0])===label&&text(n.children[1])==='none').length===1,'empty stats heading missing: '+label);
 assert(errors.length===0,'unexpected errors');
 const pending=[];call=(name,args,signal)=>new Promise(resolve=>pending.push(resolve));
 const another=holdStatsPanel(view);another.open=true;const older=another.attrs.ontoggle();
 const choice=nodes(another).find(n=>n.tag==='select');choice.value='30d';const newer=choice.attrs.onchange();
 pending[1]({...stats,totals:{...stats.totals,skew_note:'newer snapshot'}});await newer;
 pending[0]({...stats,totals:{...stats.totals,skew_note:'older snapshot'}});await older;
 assert(text(another).includes('newer snapshot')&&!text(another).includes('older snapshot'),'late response replaced current window');
 const cancelled=choice.attrs.onchange();view.controller.signal.aborted=true;pending[2](stats);await cancelled;
 assert(text(another).includes('newer snapshot'),'aborted view painted stats');

 })().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
