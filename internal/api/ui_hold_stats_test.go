package api_test

import (
	"encoding/json"
	"os/exec"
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

func TestUIHoldStatsSummaryAndCoverage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/status.js").Body.String()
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
 const panel=h('div',{},...holdStatsRows(stats)),rows=nodes(panel).filter(n=>n.attrs.class==='setting-row');
 assert(rows.length>=10&&rows.every(n=>!/[\r\n]/.test(text(n))),'stats rows must remain on one line');
 for(const label of ['Top exec runs (up to 5)','Top hold runs (up to 5)'])assert(rows.filter(n=>text(n.children[0])===label).length===1,'stats heading must appear once: '+label);
 const words=holdStatsRows(stats).map(text).join(' ');
 for(const value of ['one run exceeds 25% of activity','12 total; 1 median/run','10 total; 0.5 median/run','4 total; 0.5 median/run','origin/team/a','origin/team/b','exec-run','hold-run','83.3%','90.0%','unknown total; unknown median'])assert(words.includes(value),'missing stats row: '+value+' '+words);
 stats.partial=true;stats.partial_reason='time budget reached';stats.covered_sequence=42;
 const partial=holdStatsRows(stats).map(text).join(' ');assert(partial.includes('partial: time budget reached')&&partial.includes('42'),'partial coverage missing');
 stats.totals.top_exec_runs=[];stats.totals.top_hold_runs=[];
 const empty=nodes(h('div',{},...holdStatsRows(stats))).filter(n=>n.attrs.class==='setting-row');
 for(const label of ['Top exec runs (up to 5)','Top hold runs (up to 5)'])assert(empty.filter(n=>text(n.children[0])===label&&text(n.children[1])==='none').length===1,'empty stats heading missing: '+label);
 `
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
