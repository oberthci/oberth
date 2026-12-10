import {readFile,readdir} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const root=new URL('../../internal/api/ui/',import.meta.url),read=name=>readFile(new URL(name,root),'utf8');
test('Issues, Runs and Repositories call one shared tab strip renderer',async()=>{
 let definitions=0;
 for(const name of await readdir(root))if(name.endsWith('.js'))definitions+=((await read(name)).match(/function viewTabs\(/g)||[]).length;
 assert.equal(definitions,1);
 for(const name of ['issue-views.js','run-views.js','lists.js'])assert.match(await read(name),/viewTabs\(/,name);
});
test('All starts each primary strip and shared counts keep 1167 ungrouped',async()=>{
 const box={};vm.createContext(box);
 for(const name of ['issues.js','issue-views.js','run-views.js'])vm.runInContext(await read(name),box);
 assert.equal(vm.runInContext('issueViews[0][0]',box),'all');assert.equal(vm.runInContext('runViews[0][0]',box),'all');
 assert.equal(vm.runInContext('number(1167)',box),'1167');
});
