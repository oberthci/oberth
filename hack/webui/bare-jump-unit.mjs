import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={URLSearchParams,location:{search:''},visibleRepo:()=>true,params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString()};
vm.createContext(box);
for(const name of ['issue-views.js','jump.js'])vm.runInContext(await readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8'),box);
const view={jumpData:{choice:{}}};
for(const page of ['issues','runs','repos','status'])test('issue 2250: bare number offers the issue first on '+page,()=>{
 const suggestions=JSON.parse(JSON.stringify(box.jumpSuggestions('2232',view,page)));
 assert.equal(suggestions[0]?.href,'/issues/2232');
 if(page==='runs')assert.deepEqual(suggestions[1],{label:'Branch 2232',kind:'branch',href:'/runs?ref=refs%2Fheads%2F2232&view=all',score:3,order:5});
});

test('Enter opens the issue and one ArrowDown reaches the numeric branch on Runs and run detail',()=>{
 const element=(tag,attrs={},...children)=>({tag,attrs,children,value:attrs.value,setAttribute(k,v){this.attrs[k]=v;},removeAttribute(k){delete this.attrs[k];},replaceChildren(...nodes){this.children=nodes;}});
 for(const pathname of ['/runs','/runs/abcdef123456'])for(const branch of [false,true]){
  const region=element('div');let destination;
  box.h=element;box.document={querySelector:selector=>selector==='#header-jump input'?null:region,fonts:{ready:Promise.resolve()}};
  box.ResizeObserver=class {observe(){} disconnect(){}};view.controller=new AbortController();box.navigate=href=>{destination=href;};box.location={pathname,search:'?repos=origin%2Fteam%2Fapi'};
  box.mountHeaderJump(view,'runs');
  const input=region.children[0];input.value='2232';input.attrs.oninput();
  assert.equal(input.attrs['aria-activedescendant'],'jump-option-0');
  if(branch)input.attrs.onkeydown({key:'ArrowDown',preventDefault(){}});
  input.attrs.onkeydown({key:'Enter',preventDefault(){}});
  assert.equal(destination,branch?'/runs?repos=origin%2Fteam%2Fapi&ref=refs%2Fheads%2F2232&view=all':'/issues/2232'+box.location.search);
 }
});
