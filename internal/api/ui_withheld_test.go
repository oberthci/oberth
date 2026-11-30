package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestWebUIWithheldPassUsesNeutralStatusAndBar(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	source, err := os.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(string(source))
	reasons, _ := json.Marshal([]string{admissioncontract.CredentialWithheldReason, admissioncontract.CredentialUnverifiedReason})
	program := fmt.Sprintf(`const vm=require('node:vm');
function element(){return {attrs:{},children:[],dataset:{},append(...children){this.children.push(...children)},setAttribute(key,value){this.attrs[key]=value},addEventListener(){},querySelector(){return element()}}}
const box={document:{createElement:element,querySelector:element,querySelectorAll(){return []},documentElement:element(),addEventListener(){}},window:{addEventListener(){}},localStorage:{getItem(){return null},setItem(){}},setInterval(){}};
vm.createContext(box);
vm.runInContext(%s.replace(/\nroute\(\);\s*$/,''),box);
for(const reason of %s){
 const status=box.state('passed',reason);
 if(status.attrs.class!=='state other'||status.children[0].attrs.class!=='mark other')throw Error('withheld pass is green: '+reason);
 const bar=box.recentRuns([{id:'run',status:'passed',ref:'refs/heads/main',display_reason:reason}]).children[0];
 if(bar.attrs.class!=='bar other'||!bar.attrs.title.endsWith(reason))throw Error('withheld strip lost qualification: '+reason);
}
if(box.state('passed','').attrs.class!=='state passed')throw Error('ordinary pass lost green');
if(box.state('failed',%s[0]).attrs.class!=='state failed')throw Error('withheld failure lost red');
console.log('withheld statuses and strips are neutral; ordinary pass and failure retain colours');`, encoded, reasons, reasons)
	out, err := exec.CommandContext(t.Context(), "node", "-e", program).CombinedOutput()
	if err != nil {
		t.Fatalf("web withheld pass: %v %s", err, out)
	}
}
