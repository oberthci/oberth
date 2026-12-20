//go:build !ci_go

package api_test

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"os"
	"os/exec"
	"testing"
)

func TestWebUIWithheldPassUsesNeutralStatusAndBar(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not installed")
	}
	var source []byte
	for _, name := range []string{"ui/lists.js", "ui/app.js"} {
		part, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		source = append(append(source, part...), '\n')
	}
	encoded, _ := json.Marshal(string(source))
	reasons, _ := json.Marshal([]string{admissioncontract.CredentialWithheldReason, admissioncontract.CredentialUnverifiedReason, "passed before patch", "passed before patch; not predictive"})
	program := fmt.Sprintf(`const vm=require('node:vm');
const box={h:(tag,attrs,...children)=>({tag,attrs,children:children.flat()}),statusGlossary:{},assistMark:()=>null};
 vm.createContext(box);
 const source=%s, app=source.slice(source.indexOf('function state('),source.indexOf('setInterval('));
 const list=source.slice(source.indexOf('function recentRuns('),source.lastIndexOf('"use strict";'));
 vm.runInContext(app+'\n'+list,box);
for(const reason of %s){
 const status=box.state('passed',reason);
 if(status.attrs.class!=='state other'||status.children[0].attrs.class!=='mark other')throw Error('withheld pass is green: '+reason);
 const bar=box.recentRuns([{id:'run',status:'passed',ref:'refs/heads/main',display_reason:reason}]).children[0];
 if(bar.attrs.class!=='hist-other')throw Error('withheld strip lost qualification: '+reason);
}
if(box.state('passed','').attrs.class!=='state passed')throw Error('ordinary pass lost green');
if(box.state('failed',%s[0]).attrs.class!=='state failed')throw Error('withheld failure lost red');
console.log('withheld statuses and strips are neutral; ordinary pass and failure retain colours');`, encoded, reasons, reasons)
	out, err := exec.CommandContext(t.Context(), "node", "-e", program).CombinedOutput()
	if err != nil {
		t.Fatalf("web withheld pass: %v %s", err, out)
	}
}
