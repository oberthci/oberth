package api_test

import (
	"encoding/json"
	"os/exec"
	"slices"
	"testing"
)

type stepMarkRow struct {
	Columns int
	Marks   []map[string]string
}

func TestUIStepAssistanceMarks(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable; run at the UI gate")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat().filter(c=>c!==null&&c!==undefined)});
const state=s=>h('span',{class:'state'},s),clock=()=>h('time',{},'1s');
const document={querySelector:s=>({content:{cloneNode:()=>({tag:'svg'})}})};
` + source + `
const steps=[{plan_path:'build',name:'build',status:'passed',credential_intent:true,assist_count:3},
{plan_path:'',name:'root',status:'failed',assist_count:2},{plan_path:'build/child',name:'build',status:'passed',assist_count:0},
{plan_path:'plain',name:'plain',status:'passed'}];
process.stdout.write(JSON.stringify(stepRows({},steps,'',null).map(row=>({columns:row.children.length,marks:row.children[2].children.map(mark=>mark.attrs)}))));`
	raw, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(raw), err)
	}
	var rows []stepMarkRow
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 4 {
		t.Fatal(string(raw), err)
	}
	for i, want := range []string{"assisted ×3", "assisted ×2", "", ""} {
		checkStepAssistanceMark(t, rows[i], want)
	}
	if len(rows[0].Marks) != 2 || rows[0].Marks[0]["class"] != "secret" {
		t.Fatal("assistance displaced the secret mark", string(raw))
	}
}

func checkStepAssistanceMark(t *testing.T, row stepMarkRow, want string) {
	t.Helper()
	if row.Columns != 4 {
		t.Fatal("step layout changed", row)
	}
	got := ""
	for _, mark := range row.Marks {
		if mark["class"] == "assist-mark" {
			got = mark["title"]
			if mark["aria-label"] != got || mark["role"] != "img" {
				t.Fatal("assistance mark has no accessible count", row)
			}
		}
	}
	if got != want {
		t.Fatal("step assistance mark/count differs", row)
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
