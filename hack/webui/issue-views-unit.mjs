import {readFile,readdir} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={URLSearchParams,milestoneAgents:()=>null};vm.createContext(box);
vm.runInContext(await readFile(new URL('../../internal/api/ui/issue-views.js',import.meta.url),'utf8'),box);
const plain=v=>JSON.parse(JSON.stringify(v));
test('viewTabs is the sole owner of tab strip rendering across UI assets',async()=>{
 const root=new URL('../../internal/api/ui/',import.meta.url),owners=[];
 for(const name of await readdir(root))if(name.endsWith('.js')){
  const source=await readFile(new URL(name,root),'utf8');
  owners.push(...Array.from(source.matchAll(/["']lens-tabs\b/g),()=>name));
 }
 assert.deepEqual(owners,['issue-views.js'],'a second tab renderer duplicates navigation, disabled and ARIA decisions');
 assert.match(box.viewTabs.toString(),/["']lens-tabs\b/);
});
test('shared tabs preserve zero, unknown, omitted counts, tones and reachable empty detail',()=>{
 const tabsBox={h:(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null)}),number:String};
 vm.createContext(tabsBox);vm.runInContext(box.viewTabs.toString(),tabsBox);
 const defs=[['empty','Empty',0,'stuck'],['known','Known',12,'close'],['unknown','Unknown',null],['description','Description']];
 for(const disableEmpty of [true,false]){
  const calls=[],tabs=tabsBox.viewTabs(defs,'empty',key=>{calls.push(key);return '/tabs?view='+key;},'Views',disableEmpty);
  assert.equal(tabs.attrs.role,'navigation');assert.equal(tabs.attrs['aria-label'],'Views');
  for(const [index,tab] of tabs.children.entries()){
   const [key,,count,tone]=defs[index],disabled=disableEmpty&&count===0;
   assert.equal(tab.tag,disabled?'span':'a');assert.equal(tab.attrs.href,disabled?null:'/tabs?view='+key);
   assert.equal(tab.attrs['aria-disabled'],disabled?'true':null);assert.equal(tab.attrs['aria-current'],key==='empty'?'page':null);
   assert.equal(tab.attrs.class,'ltab '+key+(tone?' '+tone:'')+(disabled?' none':''));
   assert.equal(tab.children.length,count===undefined?1:2);
   if(count!==undefined)assert.equal(tab.children[1].children[0],count===null?'?':String(count));
  }
  assert.deepEqual(calls,disableEmpty?['known','unknown','description']:defs.map(([key])=>key));
 }
});
function reader(rows) {
 return async q=>{
  let selected=rows.filter(i=>(q.state==='all'||(q.state||'open')===i.state)&&(!q.working||i.working)&&(!q.work_status||q.work_status===i.status)&&(!(q.stale===true||q.stale==='true')||i.stale)&&(!q.exclude_stale||!i.stale));
  const total=selected.length;
  if(q.before)selected=selected.filter(i=>i.id<Number(q.before));
  if(q.after)selected=selected.filter(i=>i.id>Number(q.after));
  selected=q.after?selected.slice(-(q.limit||50)):selected.slice(0,q.limit||50);
  const offset=selected.length?rows.filter(i=>(q.state==='all'||(q.state||'open')===i.state)&&(!q.working||i.working)&&(!q.work_status||q.work_status===i.status)&&(!(q.stale===true||q.stale==='true')||i.stale)&&(!q.exclude_stale||!i.stale)&&i.id>selected[0].id).length:rows.filter(i=>(q.state==='all'||(q.state||'open')===i.state)&&(!q.working||i.working)&&(!q.work_status||q.work_status===i.status)&&(!(q.stale===true||q.stale==='true')||i.stale)&&(!q.exclude_stale||!i.stale)&&i.id>Number(q.after||q.before||0)).length;
  return {issues:selected,total,offset,next_before:selected.length&&offset+selected.length<total?selected.at(-1).id:0,next_after:selected.length&&offset?selected[0].id:0,counts:{},milestones:[]};
 };
}
const rows=Array.from({length:237},(_,k)=>({id:900-k*3,state:'open',status:k%3?'waiting':'review',stale:k%4===0}));
test('two-status views page forward and back without skipped or duplicated rows',async()=>{
 box.readIssuePage=reader(rows);
 const pages=[];let before;
 do {const p=await box.readIssueView({before},'waiting');pages.push(p);before=p.next_before;}while(before);
 assert.deepEqual(pages.flatMap(p=>plain(p.issues).map(i=>i.id)),rows.map(i=>i.id));
 assert.deepEqual(pages.map(p=>p.offset),[0,50,100,150,200]);
 for(let k=pages.length-1;k>0;k--){const p=await box.readIssueView({after:pages[k].next_after},'waiting');assert.deepEqual(plain(p.issues),plain(pages[k-1].issues));assert.equal(p.offset,pages[k-1].offset);}
});
test('merge handles one empty status and cursors outside both streams',async()=>{
 box.readIssuePage=reader(rows.filter(i=>i.status==='waiting'));
 for(const q of [{},{before:10000},{after:1},{before:1},{after:10000}]){
  const p=await box.readIssueView(q,'waiting'),expected=await box.readIssuePage({...q,work_status:'waiting'});
  assert.deepEqual(plain(p.issues),plain(expected.issues));assert.equal(p.offset,expected.offset);assert.equal(p.total,expected.total);
 }
});
test('in progress selects leases across arbitrarily long idle stretches and keeps exact paging',async()=>{
 const active=Array.from({length:351},(_,k)=>({id:600-k,state:'open',status:'active',stale:k>40&&k<290,working:k<=40||k>=290}));
 box.readIssuePage=reader(active);
 const p=await box.readIssueView({},'moving'),q=await box.readIssueView({before:p.next_before},'moving'),r=await box.readIssueView({after:q.next_after},'moving');
 const clean=active.filter(i=>!i.stale);
 assert.deepEqual(plain(p.issues),clean.slice(0,50));assert.equal(p.total,clean.length);assert.equal(q.offset,50);assert.deepEqual(plain(r.issues),plain(p.issues));
});
test('All counts and reads include closed issues only with a milestone',async()=>{
 assert.equal(box.issueViewCount({working:4,active:7,stale_active:3},'moving'),4);
 assert.equal(box.issueViewCount({landed:null,released:1},'close'),null);
 for(const choice of [{},{milestone:'7'},{unassigned:'true'}]){
  const scoped=!!choice.milestone;
  assert.equal(box.issueViewState('all',choice),scoped?'all':'open');
  assert.equal(box.issueViewCount({open:24,closed:3},'all',choice),scoped?27:24);
  assert.equal(box.issueViewCount({open:24,closed:3},'closed',choice),3);
  const calls=[];box.readIssuePage=async q=>{calls.push(q);return {};};await box.readIssueView(choice,'all');
  assert.equal(calls.length,1);assert.equal(calls[0].state,scoped?'all':'open');
 }
});

test('zero view counts are disabled text and positive tabs keep explicit view links',()=>{
 box.h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(),append(...nodes){this.children.push(...nodes);}});
 box.statusInfo=word=>box.h('button',{},word);
 box.number=value=>String(value||0);
 box.params=values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString();
 const controls=box.issueViewTabs({counts:{open:2,waiting:1}},{view:'moving'},0),tabs=controls.children.filter(n=>n.attrs?.class?.startsWith('ltab'));
 assert.ok(tabs.find(n=>n.attrs.class.includes('stuck')).children.some(n=>n.tag==='button'),'Stuck has its glossary control');
 assert.equal(tabs.length,7);
 for(const tab of tabs){
  const zero=tab.children[1].children[0]==='0';
  assert.equal(tab.tag,zero?'span':'a');
  if(zero){assert.equal(tab.attrs['aria-disabled'],'true');assert.equal(tab.attrs.href,null);}
  else assert.ok(new URL(tab.attrs.href,'http://test').searchParams.has('view'));
 }
 assert.equal(tabs[0].children[0],'All');assert.equal(tabs[1].attrs['aria-current'],'page');
});

test('moving reads one working stream without status or stale probes',async()=>{
 const calls=[];box.readIssuePage=async q=>{calls.push(q);return {issues:[],total:0,offset:0,counts:{}};};
 await box.readIssueView({},'moving');await box.readIssueView({before:4},'moving');
 assert.equal(calls.length,2);assert.ok(calls.every(q=>q.working==='true'&&!q.work_status&&!q.stale&&!q.workspace));
});
test('legacy statuses use the same definitions as view reads and counts',async()=>{
 for(const [status,view] of [['active','moving'],['todo','todo'],['landed','close'],['released','close'],['review','waiting'],['waiting','waiting']]){
  assert.equal(box.legacyIssueView({work_status:status}),view);
  assert.equal(box.issueViewCount({[status]:2,working:2},view),2);
  const calls=[];box.readIssuePage=async q=>{calls.push(q);return {issues:[],total:0,offset:0,counts:{}};};
  await box.readIssueView({},view,undefined,0);assert.ok(calls.some(q=>view==='moving'?q.working==='true':q.work_status===status));
 }
 assert.equal(box.legacyIssueView({state:'closed',stale:'true'}),'closed');
 assert.equal(box.legacyIssueView({stale:'true',work_status:'active'}),'stuck');
});

test('workspace adapter lets count-only reads avoid the workspace payload',async()=>{
 const calls=[],adapter={upstreamIssues:async choice=>{calls.push(choice);return {issues:[],counts:{open:3}};}};vm.createContext(adapter);
 vm.runInContext(await readFile(new URL('../../internal/api/ui/issue-data.js',import.meta.url),'utf8'),adapter);
 await adapter.readIssuePage({limit:1,returnView:"moving"});await adapter.readIssuePage({limit:1},undefined,true);
 assert.equal(Object.hasOwn(calls[0],"returnView"),false);
 assert.equal(calls[0].workspace,false);assert.equal(calls[1].workspace,true);
});
test('one changed view definition updates counts, reads and legacy links together',async()=>{
 vm.runInContext('issueViewDefinitions.waiting.statuses=["review"]',box);
 try{
  assert.equal(box.issueViewCount({waiting:7,review:3},'waiting'),3);
  assert.equal(box.legacyIssueView({work_status:'waiting'}),undefined);
  const calls=[];box.readIssuePage=async q=>{calls.push(q);return {issues:[],total:0,offset:0,counts:{}};};
  await box.readIssueView({},'waiting');assert.equal(calls.length,1);assert.equal(calls[0].work_status,'review');
 }finally{vm.runInContext('issueViewDefinitions.waiting.statuses=["waiting","review"]',box);}
});

test('moving rows start without waiting for workspace metadata',async()=>{
 let finish;const calls=[];
 box.readIssuePage=q=>{calls.push(q);return new Promise(resolve=>{finish=()=>resolve({issues:[],total:4,offset:0,counts:{}});});};
 const pending=box.readIssueView({},'moving');
 assert.equal(calls.length,1);assert.equal(calls[0].working,'true');assert.equal(calls[0].work_status,null);
 finish();assert.equal((await pending).total,4);
});

test('milestone All pages include both states without gaps in either direction',async()=>{
 const rows=Array.from({length:137},(_,k)=>({id:900-k,state:k%3?'open':'closed',status:'todo'}));
 box.readIssuePage=reader(rows);const pages=[];let before;
 do {const p=await box.readIssueView({milestone:'7',before},'all');pages.push(p);before=p.next_before;}while(before);
 assert.deepEqual(pages.flatMap(p=>plain(p.issues)),rows);assert.deepEqual(pages.map(p=>p.offset),[0,50,100]);
 for(let k=pages.length-1;k>0;k--){const p=await box.readIssueView({milestone:'7',after:pages[k].next_after},'all');assert.deepEqual(plain(p.issues),plain(pages[k-1].issues));}
});
test('milestone navigation clears status and cursors while retaining visible scope',()=>{
 const choice={view:'moving',before:9,after:10,state:'closed',work_status:'active',stale:'true',kind:'manual',milestone:8,unassigned:'true',query:'term',returnView:'moving',repo:'origin/team/api',label:'ready'};
 const q=new URL(box.milestoneURL(choice,7),'http://test').searchParams;
 assert.equal(q.get('view'),'all');assert.equal(q.get('milestone'),'7');assert.equal(q.get('returnView'),'all');
 for(const key of ['before','after','state','work_status','stale','kind','unassigned'])assert.equal(q.has(key),false,key);
 for(const key of ['repo','label','query'])assert.equal(q.get(key),choice[key]);
 const clear=new URL(box.milestoneURL(choice,''),'http://test').searchParams;
 assert.equal(clear.get('view'),'moving');assert.equal(clear.has('milestone'),false);assert.equal(clear.has('unassigned'),false);
});
