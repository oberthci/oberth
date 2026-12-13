import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
const box={h:(tag,attrs,...children)=>({tag,...attrs,textContent:children.flat().map(n=>n?.textContent??n??'').join('')}),statusGlossary:{}};
vm.createContext(box);
for (const name of ['issue-data.js','issue-views.js','issues.js']) vm.runInContext(await uiSource(name),box);
for (const view of ['working','review','blocked','idle','merged','backlog','closed']) {
 const issue=box.workspaceIssue({view,work_status:'waiting'});
 assert.equal(issue.status,view,'web must use the server view');
 assert.equal(box.workChip(issue.status).textContent,vm.runInContext('issueViewTitle('+JSON.stringify(view)+')',box),'one view vocabulary');
}
assert.equal(box.workspaceIssue({work_status:'review'}).status,undefined,'no legacy status fallback');
