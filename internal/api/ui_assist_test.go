package api_test

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

type stepMarkRow struct {
	Columns int
	Marks   []map[string]string
	Secret  bool
}

func TestUIStepRailAssistanceMarks(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable; run at the UI gate")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat().filter(c=>c!==null&&c!==undefined)});
const notEvidence=()=>false,clock=()=>h('time',{},'1s');
const document={querySelector:s=>({content:{cloneNode:()=>({tag:'svg'})}})};
` + source + `
const steps=['picked-up','fixed','gave-up',''].map((assist_state,i)=>({plan_path:['build','','build/child','plain'][i],name:'build',status:'running',assist_count:3,assist_state,credential_intent:true}));
process.stdout.write(JSON.stringify(stepRows({},steps,'',null).map(row=>({columns:row.children.length,marks:row.children[1].children.filter(mark=>(mark.attrs?.class||'').startsWith('assist-mark')).map(mark=>mark.attrs),secret:row.children[1].children.some(mark=>mark.attrs?.class==='secret')}))));`
	raw, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(raw), err)
	}
	var rows []stepMarkRow
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 4 {
		t.Fatal(string(raw), err)
	}
	for i, want := range []string{"picked-up", "fixed", "gave-up", ""} {
		checkStepAssistanceMark(t, rows[i], want)
	}
}

func checkStepAssistanceMark(t *testing.T, row stepMarkRow, want string) {
	t.Helper()
	if row.Columns != 3 || !row.Secret {
		t.Fatal("step columns or secret mark changed", row)
	}
	if want == "" {
		if len(row.Marks) != 0 {
			t.Fatal("count invented assistance state", row)
		}
		return
	}
	if len(row.Marks) != 1 {
		t.Fatal("missing wrench", row)
	}
	mark := row.Marks[0]
	if mark["title"] != "assist: "+strings.ReplaceAll(want, "-", " ") || mark["aria-label"] != "assist: "+strings.ReplaceAll(want, "-", " ") || mark["role"] != "img" || mark["class"] != "assist-mark "+want {
		t.Fatal("wrong accessible state", row)
	}
}

func TestUIAssistAvailabilityDisplayIsShort(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := source + `
const base={assist_requested:true,assist_steps:['long'.repeat(100)]};
process.stdout.write(JSON.stringify([assistSummary({...base,assist_count:0}),assistSummary({...base,assist_count:7}),assistSummary({...base,assist_count:0,display_reason:'assisted; not evidence'}),assistSummary({assist_requested:false}),runMessage({...base,assist_count:0,display_reason:"test failed"}),assistSummary({assist_requested:false,assist_note:'assist unavailable; running normally'})]));`
	raw, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(raw), err)
	}
	var got []string
	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"assist available (unused)", "assisted ×7", "", "", "test failed", ""}) {
		t.Fatal(string(raw))
	}
	for _, text := range got {
		if len([]rune(text)) > 40 {
			t.Fatal("unbounded summary", text)
		}
	}
}

// The stale state reuses the existing step state (colour and tooltip): no new label (owner rule).
func TestUIStepPassedBeforePatchState(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat().filter(c=>c!==null&&c!==undefined)});
const notEvidence=reason=>reason==='passed before patch',clock=()=>h('time',{},'1s');
` + source + `
const step={plan_path:'contracts',name:'contracts',status:'passed',display_reason:'passed before patch'};
const row=stepRow({},step,'',null);
if(row.children.length!==3||row.children[0].attrs.title!==step.display_reason||!row.children[0].attrs.class.includes('other'))throw Error('step state lost stale qualification');
if(row.children[1].children.length!==1)throw Error('stale step gained a label');
const plain=stepRow({},{...step,display_reason:''},'',null);
if(plain.children[0].attrs.title!=='passed'||plain.children[0].attrs.class.includes('other'))throw Error('ordinary step gained stale state');`
	if raw, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(raw), err)
	}
}
