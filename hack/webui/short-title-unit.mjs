import {test} from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {uiSource} from '../test-support/ui-source.mjs';
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(n=>n!=null)});
const text=n=>typeof n==='object'?n.children.map(text).join(''):String(n);
const find=(n,fn)=>typeof n==='object'?(fn(n)?n:n.children.map(c=>find(c,fn)).find(Boolean)):null;
const box={h,releasedText:()=>null,issueLabels:()=>[],clock:()=>null,time:()=>null,runOrigin:()=>null};vm.createContext(box);
for(const file of ['issue-data.js','issue-views.js','run-views.js'])vm.runInContext(await uiSource(file),box);
test('issue list, fallback and hover keep authored names separate',()=>{
 for(const short_title of ['Brief invented name','',undefined]){
  const issue={id:1,title:'Full invented task',short_title};
  box.issue=issue;
  const label=box.issueTitleCell(issue).children[0];
  assert.equal(text(label),short_title||issue.title);assert.equal(label.attrs.title,issue.title);
  assert.equal(label.attrs['data-short-title'],short_title?'true':null);
 }
});
test('linked run facts prefer short names and retain full hover',()=>{
 for(const short_title of ['Brief invented name','']){
  const issue={id:1,title:'Full invented task',short_title};
  const link=find(box.runFacts({issues:[issue]}),n=>n.tag==='a');
  assert.equal(text(link),'#1 '+(short_title||issue.title));assert.equal(link.attrs.title,issue.title);
 }
});

test('priority mark is one letter with its full accessible name inside the existing title cell',()=>{
 for(const [priority,letter] of [['high','H'],['medium','M'],['low','L']]){
  const cell=box.issueTitleCell({title:'Priority example',priority});
  const mark=find(cell,n=>n.attrs.class==='issue-priority '+priority);
  assert.ok(mark);assert.equal(text(mark),letter);assert.equal(mark.attrs.title,'Priority: '+priority);
  assert.equal(mark.attrs.role,'img');assert.equal(mark.attrs['aria-label'],mark.attrs.title);
  assert.equal(cell.attrs.class,'issue-title');
 }
});
