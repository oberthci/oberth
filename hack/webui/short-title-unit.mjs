import {test} from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {uiSource} from '../test-support/ui-source.mjs';
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(n=>n!=null)});
const text=n=>typeof n==='object'?n.children.map(text).join(''):String(n);
const find=(n,fn)=>typeof n==='object'?(fn(n)?n:n.children.map(c=>find(c,fn)).find(Boolean)):null;
const box={h,statusGlossary:{},releasedText:()=>null,issueLabels:()=>[],clock:()=>null,time:()=>null,runOrigin:()=>null};vm.createContext(box);
for(const file of ['issue-data.js','issue-views.js','run-views.js','issues.js'])vm.runInContext(await uiSource(file),box);
test('linked run facts prefer short names and retain full hover',()=>{
 for(const short_title of ['Brief invented name','']){
  const issue={id:1,title:'Full invented task',short_title};
  const link=find(box.runFacts({id:'45454545454545454545454545454545',issues:[issue]}),n=>n.attrs.class==='run-issue-list').children[0];
  assert.equal(text(link),'#1 '+(short_title||issue.title));assert.equal(link.attrs.title,issue.title);
 }
});
