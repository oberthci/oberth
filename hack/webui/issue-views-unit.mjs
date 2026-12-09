import {readFile,readdir} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={URLSearchParams};vm.createContext(box);
vm.runInContext(await readFile(new URL('../../internal/api/ui/issue-views.js',import.meta.url),'utf8')+';globalThis.defaultIssueView=defaultIssueView;',box);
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
  let selected=rows.filter(i=>(q.state||'open')===i.state&&(!q.work_status||q.work_status===i.status)&&(!(q.stale===true||q.stale==='true')||i.stale));
  const total=selected.length;
  if(q.before)selected=selected.filter(i=>i.id<Number(q.before));
  if(q.after)selected=selected.filter(i=>i.id>Number(q.after));
  selected=q.after?selected.slice(-(q.limit||50)):selected.slice(0,q.limit||50);
  const offset=selected.length?rows.filter(i=>(q.state||'open')===i.state&&(!q.work_status||q.work_status===i.status)&&(!(q.stale===true||q.stale==='true')||i.stale)&&i.id>selected[0].id).length:rows.filter(i=>(q.state||'open')===i.state&&(!q.work_status||q.work_status===i.status)&&(!(q.stale===true||q.stale==='true')||i.stale)&&i.id>Number(q.after||q.before||0)).length;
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
test('in progress excludes arbitrarily long stale stretches and keeps exact paging',async()=>{
 const active=Array.from({length:351},(_,k)=>({id:600-k,state:'open',status:'active',stale:k>40&&k<290}));
 box.readIssuePage=reader(active);
 const p=await box.readIssueView({},'moving'),q=await box.readIssueView({before:p.next_before},'moving'),r=await box.readIssueView({after:q.next_after},'moving');
 const clean=active.filter(i=>!i.stale);
 assert.deepEqual(plain(p.issues),clean.slice(0,50));assert.equal(p.total,clean.length);assert.equal(q.offset,50);assert.deepEqual(plain(r.issues),plain(p.issues));
});
test('counts preserve unknown delivery and views choose moving, stuck, all',()=>{
 assert.equal(box.issueViewCount({active:7},'moving',3),4);
 assert.equal(box.issueViewCount({landed:null,released:1},'close'),null);
 for(const [counts,stale,want] of [[{active:2,stale:3},1,'moving'],[{active:2,stale:3},2,'stuck'],[{active:0,stale:0},0,'all']])assert.equal(box.defaultIssueView(counts,stale),want);
});

test('stale active counters stream multiple pages, include child counts and keep unassigned',async()=>{
 box.readIssuePage=reader(Array.from({length:137},(_,k)=>({id:900-k,state:'open',status:'active',stale:true,milestone:k%3===0?2:k%3===1?3:null})));
 const data=await box.staleActiveCounts({aborted:false});assert.equal(data.total,137);
 const counts=box.milestoneStaleCounts(data.counts,[{id:1},{id:2,milestone:1},{id:3}]);
 assert.equal(counts.get(1),46);assert.equal(counts.get(2),46);assert.equal(counts.get(3),46);assert.equal(counts.get(0),45);
});
test('zero view counts are disabled text and positive tabs keep explicit view links',()=>{
 box.h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat()});
 box.number=value=>String(value||0);
 box.params=values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString();
 const controls=box.issueViewTabs({counts:{open:2,waiting:1}},{view:'moving'},0),tabs=controls.children[0].children;
 const hint=controls.children[1].children[0];assert.equal(hint.children[0],'Stuck also appears under its status');
 assert.equal(hint.attrs.class,'muted view-hint');
 assert.equal(tabs.length,7);
 for(const tab of tabs){
  const zero=tab.children[1].children[0]==='0';
  assert.equal(tab.tag,zero?'span':'a');
  if(zero){assert.equal(tab.attrs['aria-disabled'],'true');assert.equal(tab.attrs.href,null);}
  else assert.ok(new URL(tab.attrs.href,'http://test').searchParams.has('view'));
 }
 assert.equal(tabs[0].attrs['aria-current'],'page');
});

test('first moving page avoids newer-row probes; probes and stale streams omit workspace',async()=>{
 const calls=[],read=reader([{id:4,state:'open',status:'active',stale:false}]);
 box.readIssuePage=async q=>{calls.push(q);return read(q);};
 const page=await box.readIssueView({},'moving',undefined,0);
 assert.equal(page.offset,0);assert.equal(calls.length,1);
 await box.readIssueView({before:4},'moving');
 assert.ok(calls.filter(q=>q.limit===1).every(q=>!q.workspace));
 calls.length=0;await box.staleActiveCounts({aborted:false});
 assert.ok(calls.every(q=>!q.workspace));
});
test('legacy statuses use the same definitions as view reads and counts',async()=>{
 for(const [status,view] of [['active','moving'],['todo','todo'],['landed','close'],['released','close'],['review','waiting'],['waiting','waiting']]){
  assert.equal(box.legacyIssueView({work_status:status}),view);
  assert.equal(box.issueViewCount({[status]:2},view),2);
  const calls=[];box.readIssuePage=async q=>{calls.push(q);return {issues:[],total:0,offset:0,counts:{}};};
  await box.readIssueView({},view,undefined,0);assert.ok(calls.some(q=>q.work_status===status));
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

test('moving rows start before the independent stale total resolves',async()=>{
 let finish;const total=new Promise(resolve=>{finish=resolve;}),calls=[];
 box.readIssuePage=async q=>{calls.push(q);return {issues:[],total:4,offset:0,counts:{}};};
 const pending=box.readIssueView({},'moving',undefined,total);
 assert.equal(calls.length,1);assert.equal(calls[0].work_status,'active');
 finish(3);assert.equal((await pending).total,1);
});

test('cursor offset probes start while the independent stale total is pending',async()=>{
 let finish;const total=new Promise(resolve=>{finish=resolve;}),calls=[];
 box.readIssuePage=async q=>{calls.push(q);return {issues:q.limit===1?[]:[{id:4,stale:false}],total:1,offset:0,counts:{}};};
 const pending=box.readIssueView({before:9},'moving',undefined,total);
 await new Promise(setImmediate);
 assert.equal(calls.filter(q=>q.after===4).length,2);
 finish(0);assert.equal((await pending).total,1);
});
