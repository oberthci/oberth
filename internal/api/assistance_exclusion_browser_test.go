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
 const header=holdHeader(run);
 if(header!=='held · test'||JSON.stringify(cause)!=='{"reason":"held","step":"build"}')throw Error(JSON.stringify({header,cause}));
 run.assistance_header=cause;run.holds=[{step:'test',actionable:false,availability_unknown:true}];
 if(holdHeader(run)!=='held · build')throw Error('unknown hold changed header');
 run.holds=[{step:'test',actionable:true}];run.display_reason='step failed';
 if(holdHeader(run)!=='held · build')throw Error('terminal view changed header');
 run.assistance_header={reason:'held',step:''};
 if(holdHeader(run)!=='held · root')throw Error('root header lost');
 delete run.assistance_header;
 if(holdHeader(run)!=='')throw Error('client selected a header without server choice');
 `
	if raw, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(raw), err)
	}
}
