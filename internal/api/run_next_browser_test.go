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
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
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
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat()});
 const params=v=>new URLSearchParams(v).toString();
 const state=()=>null,refName=v=>v;
 ` + source + `
 runFacts=()=>null;
 const lines=[{name:'run_patch',arguments:{id:'12345678'},before:'review_commit_push',message:'Review the saved patch and commit it, then push for a full run.'},{name:'run_patch',arguments:{id:'12345678'},message:'Commit the patch, then push for a full run.'},...['Saved patch has expired.','Saved patch base commit is gone.','Saved patch is unavailable.'].map(message=>({name:'run_logs',arguments:{id:'12345678'},message})),{name:'run_logs',arguments:{id:'12345678'}}];
 const result=lines.map(next=>{
 const run={id:'12345678',repo:'org/app',ref:'topic',status:'passed',display_reason:'assisted; not evidence',next};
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
	want := []string{"oberth run patch 12345678 #commit; push -o oberth.run=1", "oberth run patch 12345678 #commit; push -o oberth.run=1", "Saved patch has expired.", "Saved patch base commit is gone.", "Saved patch is unavailable.", ""}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, result := range got {
		if result.Line != want[i] || result.List != "assisted; not evidence" {
			t.Fatal(i, result, want[i])
		}
	}
}
