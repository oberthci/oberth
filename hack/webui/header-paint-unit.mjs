import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=await readFile(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
test('completed page reads refit the header using the post-render width',async()=>{
 let width=118,fitted=0;
 const context={location:{search:""},document:{hidden:false},main:{},fitTabs:()=>{},updateReloadLinks:()=>{},fitHeaderJump:()=>{fitted=width;}};
 vm.createContext(context);vm.runInContext(source.slice(source.indexOf('async function redraw('),source.indexOf('function updateReloadLinks(')),context);
 const view={dirty:true,controller:new AbortController(),read:async()=>{width=103;}};
 assert.equal(await context.redraw(view,false),true);assert.equal(fitted,103);
});
