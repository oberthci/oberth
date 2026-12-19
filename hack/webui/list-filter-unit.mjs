import {uiSource} from '../test-support/ui-source.mjs';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=await readFile(process.env.FINDBOX_SOURCE || new URL('../../internal/api/ui/list-filter.js',import.meta.url),'utf8');
function context(kind='issues') {
 let timer,clock=0,due=0,refreshes=0,painted=0;
 const advance=ms=>{clock+=ms;if(timer&&clock>=due){const f=timer;timer=null;f();}};
 const inputNodes=[];
 const box={URL,URLSearchParams,Event,location:{href:'http://example.test/'+(kind==='repositories'?'repos':kind)+'?view=closed&before=8&repo=origin%2Fteam%2Fapi',search:'?view=closed&before=8&repo=origin%2Fteam%2Fapi'},
  history:{replaceState(_s,_t,path){box.location.href=new URL(path,box.location.href).href;box.location.search=new URL(box.location.href).search;}},
  h:(tag,attrs,...children)=>{const node={tag,...attrs,children,value:attrs.value||'',dispatchEvent(event){this['on'+event.type]?.(event);}};if(tag==='input')inputNodes.push(node);return node;},
  main:{querySelectorAll:()=>[]},setTimeout:(f,ms)=>{timer=f;due=clock+ms;return 1;},clearTimeout:()=>{timer=null;},refresh:()=>refreshes++,fitTabs:()=>{}};
 vm.createContext(box);vm.runInContext(source,box);
 const view={controller:new AbortController(),paint:()=>painted++,requery:()=>{},readController:new AbortController()};
 box.listFilterBar(view,{},kind);
 return {box,view,advance,input:inputNodes[0],flush:()=>{const f=timer;timer=null;f?.();},refreshes:()=>refreshes,painted:()=>painted};
}
test('lists match all promised fields, literal punctuation, and case',()=>{
 const {box}=context(),issue={id:123,title:'Cache Fix',body:'Long Text',repo:'origin/team/api',labels:['Ready']},run={id:'abcdef12',commit_sha:'FEEDFACE',repo:'origin/team/web',ref:'refs/heads/topic'};
 for(const q of ['#123','123','CACHE','long text','TEAM/API','READY'])assert.ok(box.listMatches(issue,'issues',q),q);
 for(const q of ['ABCDEF','feedface','TEAM/WEB','TOPIC'])assert.ok(box.listMatches(run,'runs',q),q);
 assert.ok(box.listMatches({repo:'origin/team/web'},'repositories','WEB'));
 assert.equal(box.listMatches(run,'runs','abcdef12 FEEDFACE'),false);
 assert.equal(box.listMatches(issue,'issues','missing'),false);
 assert.equal(box.listMatches(issue,'issues','%'),false);
});
test('issue phrases retain the server field order and empty separators',()=>{
 const {box}=context(),issue={id:123,title:'Full invented task',short_title:'Compact name',body:'Description',repo:'origin/team/api',labels:['Ready','Later']};
 for(const query of ['task Description','Description origin/team/api','Ready Later Compact','Compact name'])assert.equal(box.listMatches(issue,'issues',query),true,query);
 assert.equal(box.listMatches(issue,'issues','task Compact'),false);
 assert.equal(box.listMatches({...issue,body:''},'issues','task  origin/team/api'),true);
 assert.equal(box.listMatches({...issue,short_title:''},'issues','task Description'),true);
});
test('ten inputs perform one trailing read, replace address, reset paging and invalidate old reads immediately',()=>{
 const c=context();for(let i=1;i<=10;i++){c.input.value='abcdefghij'.slice(0,i);c.input.oninput();}
 assert.equal(c.refreshes(),0);assert.equal(c.view.revision,10);assert.ok(c.view.readController.signal.aborted);
 let q=new URL(c.box.location.href).searchParams;assert.equal(q.get('query'),'abcdefghij');assert.equal(q.get('view'),'closed');assert.equal(q.get('repo'),'origin/team/api');assert.equal(q.has('before'),false);
 c.advance(179);assert.equal(c.refreshes(),0);c.advance(1);assert.equal(c.refreshes(),1);assert.equal(c.view.filterPending,false);
});
test('Escape clears without blurring; abort cancels the trailing read; repositories only repaint',()=>{
 for(const kind of ['issues','runs','repositories']){
  const c=context(kind);c.input.value='text';c.input.oninput();
  c.input.onkeydown({key:'Escape',preventDefault(){},stopPropagation(){}});assert.equal(c.input.value,'');assert.equal(new URL(c.box.location.href).searchParams.has('query'),false);
  c.view.controller.abort();c.flush();assert.equal(c.refreshes(),0);
  if(kind==='repositories'){
   assert.equal(c.painted(),2);
   assert.equal(c.view.revision,undefined,'local filtering must not invalidate the pending first read');
  }
 }
});
test('input applies local rows before a server read and names its list',()=>{
 for(const kind of ['issues','runs','repositories']){
  const c=context(kind),calls=[];
  assert.equal(c.input.placeholder,'Filter '+kind);assert.equal(c.input['aria-label'],'Filter '+kind);
  c.box.filterLoadedRows=(view,name,text)=>calls.push({view,name,text});
  c.input.value='ready';c.input.oninput();
  if(kind!=='repositories'){assert.equal(calls.length,1);assert.equal(calls[0].view,c.view);assert.equal(calls[0].name,kind);assert.equal(calls[0].text,'ready');}
  assert.equal(c.refreshes(),0);
 }
});
test('loaded rows and their headings toggle synchronously' ,()=>{
 const c=context(),rows=[{dataset:{key:'1'}},{dataset:{key:'2'}}],heading={nextElementSibling:null};
 rows.forEach((row,i)=>{row.nextElementSibling=rows[i+1];row.classList={contains:()=>false};row.matches=()=>true;});heading.nextElementSibling=rows[0];
 c.view.listItems=[{id:1,title:'Ready'},{id:2,body:'Later'}];
 c.box.main.querySelectorAll=selector=>selector.includes('a.row')?rows:[heading];
 c.box.filterLoadedRows(c.view,'issues','ready');assert.deepEqual(rows.map(r=>r.hidden),[false,true]);
 c.box.filterLoadedRows(c.view,'issues','absent');assert.equal(heading.hidden,true);
 c.box.filterLoadedRows(c.view,'issues','');assert.deepEqual(rows.map(r=>r.hidden),[false,false]);assert.equal(heading.hidden,false);
});

test('multiple selected milestone scopes use one server page and retain the cursor',async()=>{
 const calls=[],box={URLSearchParams,selectedMilestones:choice=>choice.milestones.split(','),upstreamIssues:async query=>{calls.push(query);return {issues:[],counts:{},total:0};}};
 vm.createContext(box);vm.runInContext(await uiSource('issue-data.js'),box);
 await box.readIssuePage({milestones:'7,8',query:'needle',before:'50'},undefined,true);
 assert.equal(calls.length,1);
 assert.deepEqual(Array.from(calls[0].milestones),['7','8']);
 assert.equal(calls[0].query,'needle');assert.equal(calls[0].before,'50');assert.equal(calls[0].workspace,true);
});


test('empty milestone addresses retain their single scope, text and cursor',async()=>{
 const calls=[],box={URLSearchParams,document:{querySelector:()=>({})},selectedMilestones:choice=>choice.milestones.split(',').filter(Boolean),params:values=>new URLSearchParams(Object.entries(values).filter(([,value])=>value!=null&&value!=='')).toString(),get:async path=>{calls.push(new URL(path,'http://fixture.invalid'));return {issues:[],counts:{},total:0};}};
 vm.createContext(box);
 for(const name of ['upstreams.js','issue-data.js'])vm.runInContext(await readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8'),box);
 for(const milestones of [undefined,null,'','7,8']) {
  await box.readIssuePage({milestones,milestone:'7',query:'needle',before:'50'},undefined,true);
  const query=calls.at(-1).searchParams;
  assert.equal(query.get('query'),'needle');assert.equal(query.get('before'),'50');
  assert.equal(query.get('milestones'),milestones==='7,8'?'7,8':null);
  assert.equal(query.get('milestone'),milestones==='7,8'?null:'7');
 }
});

test('milestone panel fields reach only the metadata API read',async()=>{
 const calls=[],box={URLSearchParams,upstreamIssues:async q=>{calls.push(q);return {issues:[],counts:{},total:0};}};
 vm.createContext(box);vm.runInContext(await uiSource('issue-data.js'),box);
 await box.readIssuePage({view:'review',priority:'low',milestone_state:'closed',milestone_query:'Example'},undefined,true);
 assert.equal(calls[0].view,'review');assert.equal(calls[0].priority,'low');
 assert.equal(calls[0].milestone_state,'closed');assert.equal(calls[0].milestone_query,'Example');assert.equal(calls[0].milestone_limit,20);
 await box.readIssuePage({view:'review',milestone_query:'Example',milestone_before:8});assert.equal(Object.hasOwn(calls[1],'milestone_query'),false);assert.equal(Object.hasOwn(calls[1],'milestone_before'),false);
});

test('shared link updates retain each filter scope and unrelated URL choices',()=>{
 const {box}=context();
 const links=[{tagName:'A',href:'/issues?view=review&priority=low'},{tagName:'A',href:'/issues/7?view=review'},{tagName:'OPTION',value:'/issues?milestone=7'},{tagName:'A',href:'/runs?view=failed'}];
 box.main.querySelectorAll=()=>links;
 box.updateListLinks('milestone_query','Example plan',path=>path==='/issues'||path.startsWith('/issues/'));
 assert.equal(new URL(links[0].href,'http://test').searchParams.get('priority'),'low');
 assert.equal(new URL(links[1].href,'http://test').searchParams.get('milestone_query'),'Example plan');
 assert.equal(new URL(links[2].value,'http://test').searchParams.get('milestone_query'),'Example plan');
 assert.equal(links[3].href,'/runs?view=failed');
 box.updateListLinks('query','issue text',path=>path==='/issues');
 assert.equal(new URL(links[0].href,'http://test').searchParams.get('query'),'issue text');
 assert.equal(new URL(links[1].href,'http://test').searchParams.has('query'),false);
 box.updateListLinks('milestone_query','',path=>path==='/issues'||path.startsWith('/issues/'));
 assert.equal(new URL(links[0].href,'http://test').searchParams.has('milestone_query'),false);
});

test('changing issue text resets the panel cursor as well as the issue cursor',()=>{
 const c=context();c.box.location.href+='&milestone_before=77&milestone_query=phase';c.input.value='new';c.input.oninput();
 const q=new URL(c.box.location.href).searchParams;assert.equal(q.has('milestone_before'),false);assert.equal(q.get('milestone_query'),'phase');
});
