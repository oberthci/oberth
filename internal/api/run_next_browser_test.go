//go:build !ci_go

package api_test

import (
	"encoding/json"
	"os/exec"
	"testing"
)

func TestRunNextWebHeaderUsesServerTextWithoutChangingListMessage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser script runtime unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/list-filter.js").Body.String() + "\n" + uiRequest(f, "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat()});
 const params=v=>new URLSearchParams(v).toString();
 const state=()=>null,refName=v=>v;
 ` + source + `
 runFacts=()=>null;
 summaryLine=(text,kind)=>({text,kind});
 const run={id:'12345678',repo:'org/app',ref:'topic',status:'failed',display_reason:'test failed',next:{name:'run_logs',arguments:{id:'12345678',step:'test'}}};
 process.stdout.write(JSON.stringify({header:runHeader(run,false).find(x=>x.kind==='run-notice'),list:runMessage(run)}));`
	data, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(data), err)
	}
	var got struct {
		Header struct{ Text, Kind string }
		List   string
	}
	if err := json.Unmarshal(data, &got); err != nil || got.Header.Text != "test failed" || got.List != "test failed" {
		t.Fatal(string(data), err)
	}
}

func TestSavedPatchWebOfferAndExpiryUseWholeServerLines(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/list-filter.js").Body.String() + "\n" + uiRequest(f, "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat()});
 const params=v=>new URLSearchParams(v).toString();
 const state=()=>null,refName=v=>v;
 ` + source + `
 runFacts=()=>null;
 const lines=[{name:'run_patch',arguments:{id:'12345678'},before:'review_commit_push',message:'Review the saved patch and commit it, then push for a full run.'},{name:'run_patch',arguments:{id:'12345678'},message:'Commit the patch, then push for a full run.'},...['Saved patch has expired.','Saved patch base commit is gone.','Saved patch is unavailable.'].map(message=>({name:'run_logs',arguments:{id:'12345678'},message})),{name:'run_logs',arguments:{id:'12345678'}}];
 const displays=['git push oberth HEAD -o oberth.run=1 # review patch and commit first','oberth run patch 12345678 #commit; push -o oberth.run=1',...['Saved patch has expired.','Saved patch base commit is gone.','Saved patch is unavailable.'].map(message=>'oberth log 12345678 # '+message),'oberth log 12345678'];
 const result=lines.map((next,i)=>{
 const run={id:'12345678',repo:'org/app',ref:'topic',status:'passed',display_reason:'assisted; not evidence',next,next_display:displays[i]};
 const line=runHeader(run,false).find(x=>x.attrs?.['data-key']==='run-next');
 return {line:line?.children.join('')||'',list:runMessage(run)};
 }); process.stdout.write(JSON.stringify(result));`
	data, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(data), err)
	}
	var got []struct{ Line, List string }
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"git push oberth HEAD -o oberth.run=1 # review patch and commit first", "oberth run patch 12345678 #commit; push -o oberth.run=1", "oberth log 12345678 # Saved patch has expired.", "oberth log 12345678 # Saved patch base commit is gone.", "oberth log 12345678 # Saved patch is unavailable.", "oberth log 12345678"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, result := range got {
		if result.Line != want[i] || result.List != "assisted; not evidence" {
			t.Fatal(i, result, want[i])
		}
	}
}

func TestFailedRunAdviceWebHeaderKeepsWholeServerLine(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser script runtime unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/list-filter.js").Body.String() + "\n" + uiRequest(f, "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat()});
 const params=v=>new URLSearchParams(v).toString();
 const state=()=>null,refName=v=>v;
 ` + source + `
 runFacts=()=>null;
 const run={id:'12345678',repo:'org/app',ref:'topic',status:'failed',display_reason:'test failed'};
 const log={name:'run_logs',arguments:{id:run.id}};
 const cases=[
  [{...log,before:'push_full_run'},'No hold recorded. Fix and push with -o oberth.run=1.'],
  [{...log,before:'push_full_run'},'Hold ended without a resume. Fix and push with -o oberth.run=1.'],
  [{...log,before:'push_full_run'},'Assisted run failed. Fix and push with -o oberth.run=1.'],
  [{...log,before:'push_resume'},'No hold recorded. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.'],
  [{name:'run_get',before:'fix_commit_push'},'No hold recorded. Fix and push with -o oberth.run=1.'],
  [log,'No hold recorded. Read the run logs.']
 ];
 for(const [next,advisory] of cases) {
  const command=next.before==='push_resume'?'git push oberth HEAD -o oberth.resume=1':next.before?'git push oberth HEAD -o oberth.run=1':'oberth log 12345678';
  const advice=runHeader({...run,next,advisory,next_display:command},false).filter(node=>node.attrs?.['data-key']==='run-next');
  if(advice.length!==1||advice[0].children.join('')!==advisory+' · '+command||runMessage({...run,advisory})!=='test failed')throw Error(advisory);
  if(runHeader({...run,status:'running',advisory},false).some(node=>node.attrs?.['data-key']==='run-next'))throw Error('running advice');
 }`
	if data, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(data), err)
	}
}
