import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const root=new URL('../../',import.meta.url),box={};vm.createContext(box);
const source=await readFile(new URL('internal/api/ui/status-glossary.js',root),'utf8');
vm.runInContext(source+';globalThis.glossary=statusGlossary;globalThis.plain=plainStatuses;',box);
test('every renderable server status has a shared explanation or explicit plain entry',async()=>{
 const statuses=new Set(['landed','released','held for a fix','online','offline','requested','delivered','stale','can close','stuck','assisted','fixed','withheld detail','expired']);
 for(const path of ['internal/stepmodel/enums.go','internal/model/enums.go','internal/model/issue.go']){
  const text=await readFile(new URL(path,root),'utf8');
  for(const match of text.matchAll(/\b(?:RunStatus|StepStatus|IssueState|IssueWorkStatus|PublicationStatus|PromotionStatus)\s*=\s*"([^"]+)"/g))statuses.add(match[1]);
 }
 for(const status of statuses)assert.ok(box.glossary[status]||box.plain.includes(status),'missing status: '+status);
 assert.equal(box.glossary['invented status'],undefined);
 for(const status of ['running','passed','failed','queued'])assert.ok(box.plain.includes(status)&&!box.glossary[status]);
});
test('both pill renderers use the shared explanation',async()=>{
 for(const path of ['internal/api/ui/app.js','internal/api/ui/issues.js'])assert.match(await readFile(new URL(path,root),'utf8'),/statusInfo\(/);
});
