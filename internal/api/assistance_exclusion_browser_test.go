//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestLiveHoldHeaderPreservesFrozenWireCause(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser script runtime unavailable")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := source + `
 summaryLine=(text,kind)=>({text,kind});
 const cause={reason:'held',step:'build'};
 const run={display_reason:'held for a fix',assistance_header:{reason:'held',step:'test'},assistance_exclusion:cause,steps:[],holds:[{step:'wrong',actionable:true}]};
 const before=JSON.stringify(run);
 if(runNotice({...run,status:'running'})!==null)throw Error('live hold repeated at run level');
 if(runNotice({...run,status:'passed',display_reason:'assisted; not evidence'})?.text!=='Cannot promote: needs an unassisted pass')throw Error('passed assistance lost its promotion explanation');
 if(JSON.stringify(run)!==before||JSON.stringify(cause)!=='{"reason":"held","step":"build"}')throw Error('wire cause changed');

 `
	if raw, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(raw), err)
	}
}
