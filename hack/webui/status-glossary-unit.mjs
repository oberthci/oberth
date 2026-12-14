import {vocabularyFailures} from './rule-assertions.mjs';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const root=new URL('../../',import.meta.url),box={document:{querySelectorAll:()=>[]}};vm.createContext(box);
const source=await readFile(new URL('internal/api/ui/status-glossary.js',root),'utf8');
vm.runInContext(source+';globalThis.glossary=statusGlossary;globalThis.plain=plainStatuses;',box);
test('every renderable server status has a shared explanation or explicit plain entry',async()=>{
 const statuses=new Set(['held for a fix','online','offline','requested','delivered','working','blocked','merged','idle','assisted','fixed','withheld detail','expired']);
 for(const path of ['internal/stepmodel/enums.go','internal/model/enums.go','internal/model/issue.go']){
  const text=await readFile(new URL(path,root),'utf8');
  for(const match of text.matchAll(/\b(?:RunStatus|StepStatus|IssueState|IssueWorkStatus|PublicationStatus|PromotionStatus)\s*=\s*"([^"]+)"/g))statuses.add(match[1]);
 }
 for(const status of ['active','waiting','todo'])statuses.delete(status);
 for(const status of statuses)assert.ok(box.glossary[status]||box.plain.includes(status),'missing status: '+status);
 assert.equal(box.glossary['invented status'],undefined);
 for(const status of ['running','passed','failed','queued'])assert.ok(box.plain.includes(status)&&!box.glossary[status]);
});
test('both pill renderers use the shared glossary',async()=>{
 for(const path of ['internal/api/ui/app.js','internal/api/ui/issues.js'])assert.match(await readFile(new URL(path,root),'utf8'),/statusGlossary\[/);
});
test('qualified passes explain the run cause instead of reader permissions',async()=>{
 const app=await readFile(new URL('internal/api/ui/app.js',root),'utf8');
 const pill={h:(tag,attrs,...children)=>({tag,attrs,children}),assistMark:()=>null,statusGlossary:box.glossary};vm.createContext(pill);
 vm.runInContext(app.slice(app.indexOf('function state('),app.indexOf('setInterval(')),pill);
 const meanings={
  'resumed; not evidence':/resumed after a patch/,
  'assisted; not evidence':/agent helped/,
  'credential withheld: not default branch':/credentials.*not.*default branch/i,
  'credential withheld: default unverified':/credentials.*default branch.*verified/i,
  'passed before patch':/pass.*before.*patch/i,
  'passed before patch; not predictive':/pass.*before.*patch/i,
 };
 for(const [reason,expected] of Object.entries(meanings)){
  const rendered=pill.state('passed',reason),meaning=box.glossary[vm.runInContext('qualifiedPassMeanings',pill)[reason]];
  assert.match(meaning||'',expected,reason);assert.doesNotMatch(meaning,/Your access|private details/);
  assert.equal(rendered.attrs.class,'state other');assert.equal(rendered.attrs.title,meaning);
 }
 assert.match(box.glossary['withheld detail'],/Your access.*private details/);
 assert.equal(pill.state('passed','').attrs.class,'state passed');
 assert.equal(pill.state('failed','credential withheld: not default branch').attrs.class,'state failed');
});

test('Idle describes an ended claim without a stale clock',()=>{
 assert.equal(box.glossary.idle,'The last worker left. Someone needs to take over.');
 assert.equal(box.updateStatusGlossary,undefined);
});

test('unused workspace fields and branch cell are removed; logs select an Attempt',async()=>{
 for(const path of ['internal/api/ui/issue-data.js','internal/api/ui/issues.js'])assert.doesNotMatch(await readFile(new URL(path,root),'utf8'),/\ballCounts\b|\bfinished\b/);
 assert.doesNotMatch(await readFile(new URL('internal/api/ui/lists.js',root),'utf8'),/cells\[4\]/);
 const app=await readFile(new URL('internal/api/ui/app.js',root),'utf8');
 const run=await readFile(new URL('internal/api/ui/run.js',root),'utf8');
 assert.match(run,/"aria-label": "Attempt"/);
 assert.match(run,/class: "step-attempt"/);
 assert.doesNotMatch(app,/updateStatusGlossary/);
});

test('issue glossary has only workspace words',()=>{
 for(const status of ['active','waiting','landed','released','todo','stale'])assert.equal(box.glossary[status],undefined);
 for(const status of ['working','review','blocked','idle','merged','backlog','closed'])assert.ok(box.glossary[status]);
});

test('Open issue glossary preserves the shared All meaning for other pages',()=>{
 assert.equal(box.glossary.open,'Every open issue. Pick a tab to narrow it.');
 assert.equal(box.glossary.all,'Every item in this view. Pick a tab to narrow the list.');
 box.h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat()});
 box.statusInfo=(label,content)=>{vm.runInContext('statusTips',box).set(label,{classList:{add(){}}});return content;};
 for(const [key,title,meaning] of [['all','Open',box.glossary.open],['all','All',box.glossary.all]]){
  const content=box.tabGlossary([[key,title]],'Views');
  assert.equal(content.children[0].children[1].children[0],meaning);
 }
});

test('G5 held reason uses the same vocabulary on the server and in the UI',async()=>{
 const paths=['internal/argojob/reasons.go','internal/service/held_steps.go','internal/service/runview.go',
  'internal/stepmodel/native.go','internal/stepmodel/step.go','internal/service/native_detail.go','internal/api/ui/app.js'];
 const sources=Object.fromEntries(await Promise.all(paths.map(async path=>[path,await readFile(new URL(path,root),'utf8')])));
 assert.deepEqual(vocabularyFailures(sources),[]);
 assert.match(sources['internal/argojob/reasons.go'],/reasonHeld\s*=\s*stepmodel.ReasonHeld/);
 assert.match(sources['internal/stepmodel/step.go'],/ReasonHeld\s*=\s*"held for a fix"/);
 assert.equal(box.glossary.held,box.glossary['held for a fix']);
});
test('G5 vocabulary fixture passes and removing the rename fails',()=>{
 assert.deepEqual(vocabularyFailures({'server.go':'reasonHeld = "held for a fix"','ui.js':'"held for a fix"'}),[]);
 for(const text of ['held for debugging','verified live debugging hold'])assert.equal(vocabularyFailures({'removed.go':text})[0].rule,'G5');
});

test('unchecked patch cause keeps its qualification without repeating assistance',async()=>{
 const run={};vm.createContext(run);
 vm.runInContext(await readFile(new URL('internal/api/ui/run.js',root),'utf8'),run);
 assert.equal(run.runMessageCause({display_reason:'passed before patch; not predictive',assist_count:3}),'not evidence');
 assert.equal(run.runMessageCause({display_reason:'image pull failed',assist_count:0}),'image pull failed');
});
