//go:build !ci_go

package api_test

import (
	"encoding/json"
	"os/exec"
	"testing"
)

func TestCPUAdvisoryRendersOnRunPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser script runtime unavailable")
	}
	f := setup(t, nil)
	source := uiRequest(f, "/assets/list-filter.js").Body.String() + "\n" + uiRequest(f, "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat()});
 const params=v=>new URLSearchParams(v).toString();
 const state=()=>null,refName=v=>v,fullTimes=()=>'',time=()=>'';
 const ResizeObserver=class{observe(){}};
 ` + source + `
 runFacts=()=>null;
 summaryLine=(text,kind)=>({text,kind});
 const run={id:'run',repo:'origin/team/api',ref:'main',status:'passed',findings:[{advisory:true,path:'build',code:'cpu_request',reason:'CPU request exceeds typical use',remedy:'CPU request 1000m; typical use 80m'}]};
 run.findings.push({...run.findings[0]});
 process.stdout.write(JSON.stringify(runHeader(run,{},false).filter(x=>x.kind&&x.kind==='run-notice')));`
	body, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(body), err)
	}
	var rows []struct{ Text, Kind string }
	if err := json.Unmarshal(body, &rows); err != nil || len(rows) != 0 {
		t.Fatal(string(body), err)
	}
}
