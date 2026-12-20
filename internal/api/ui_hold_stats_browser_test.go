//go:build !ci_go

package api_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestUIHoldStatsSummaryAndCoverage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser script runtime unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/status.js").Body.String()
	app := uiRequest(f, "/assets/app.js").Body.String()
	source = app[strings.Index(app, "function countText("):strings.Index(app, "function pagePosition(")] + app[strings.Index(app, "function duration("):strings.Index(app, "function clock(")] + source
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
 stats.definitions_url='https://example.com/fix-resume-metrics.md';
 const panel=h('div',{},...holdStatsRows(stats)),rows=nodes(panel).filter(n=>String(n.attrs.class||'').split(' ').includes('setting-row'));
 assert(nodes(panel).some(n=>n.tag==='a'&&n.attrs.href===stats.definitions_url&&text(n)==='Metric definitions'),'metric definitions link missing');
 assert(rows.length===170&&rows.every(n=>!/[\r\n]/.test(text(n))),'stats rows must remain on one line');
 for(const label of ['Top exec runs (up to 5)','Top hold runs (up to 5)'])assert(rows.filter(n=>text(n.children[0])===label).length===1,'stats heading must appear once: '+label);
 const words=holdStatsRows(stats).map(text).join(' ');
 for(const value of ['Hold claims 2','Holds ended past estimate 1','Of cancelled: superseded 1','With exec, patch or resume 3','Notice returned to an agent 3','Notice returned to nobody 1','Minutes not repeated (max) 32.5','upper bound; each resumed run still needs a clean run','Opened (claim/look/exec/resume) 6','Holds not opened 4','Expired holds 3','Cancelled while held 2','one run exceeds 25% of activity','Not opened reasons','expired 2','cancelled 2','Exec sessions 12','Median execs/run 1','Holds offered 10','Median holds/run 0.5','Resumed, passed / failed 3 / 1','Resumes 4','Median resumes/run 0.5','origin/team/a','origin/team/b','exec-run','hold-run','83.3%','90.0%','Median unassisted run unknown'])assert(words.includes(value),'missing stats row: '+value+' '+words);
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
		t.Fatal("node unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/status.js").Body.String()
	app := uiRequest(f, "/assets/app.js").Body.String()
	source = app[strings.Index(app, "function countText("):strings.Index(app, "function pagePosition(")] + app[strings.Index(app, "function duration("):strings.Index(app, "function clock(")] + source
	script := `const window={}, time=v=>v, h=(tag,attrs,...children)=>({children:children.flat().filter(x=>x!=null)}); const text=n=>typeof n==='object'?n.children.map(text).join(' '):String(n);` + source + `
 const stats={totals:{window_run_count:4,run_count:4,failed_steps:7,assisted_failed_runs:3,resumed_failed_runs:1,resumed_unknown_runs:1,failed_steps_without_recorded_hold:1,released_holds:2,patches_captured:3,resumed_passed_runs:2,steps_continued:4,successful_continuations:3,median_run_minutes:6,not_offered_reasons:[{reason:'reads a secret',count:3}],refusal_count:5,refusals:[{reason:'hold changed',count:5}],release_reasons:[{reason:'other: source change',count:1}]},repositories:[],claims:{live_by_source:{push:1,run:2,explicit:3},ended_unrenewed_24h:4}};
 const words=holdStatsRows(stats).map(text).join(' ');
 for(const want of ['Runs with failed steps 3','Failed after resume 1','Resume outcome unknown 1','Hold offer unknown 1','Released holds 2','Patches captured 3','Run duration medians use completed unassisted runs.','Failed steps 7','Runs passed after resume 2','Steps continued 4','Successful continuations 3','whether they later pass or fail','Median unassisted run 6m 0s','reads a secret 3','hold changed 5','other: source change 1','Live push claims 1','Live run claims 2','Live explicit claims 3','Unrenewed claims (24h) 4'])if(!words.includes(want))throw Error('missing '+want+' '+words);`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
