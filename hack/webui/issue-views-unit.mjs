import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={URLSearchParams};vm.createContext(box);
vm.runInContext(await readFile(new URL('../../internal/api/ui/issue-views.js',import.meta.url),'utf8')+';globalThis.defaultIssueView=defaultIssueView;',box);
const plain=v=>JSON.parse(JSON.stringify(v));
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
 const counts=await box.staleActiveCounts([{id:1},{id:2,milestone:1},{id:3}],{aborted:false});
 assert.equal(counts.get(1),46);assert.equal(counts.get(2),46);assert.equal(counts.get(3),46);assert.equal(counts.get(0),45);
});
test('zero view counts are disabled text and positive tabs keep explicit view links',()=>{
 box.h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat()});
 box.number=value=>String(value||0);
 box.params=values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString();
 const tabs=box.issueViewTabs({counts:{open:2,waiting:1}},{view:'moving'},0).children;
 assert.equal(tabs.length,7);
 for(const tab of tabs){
  const zero=tab.children[1].children[0]==='0';
  assert.equal(tab.tag,zero?'span':'a');
  if(zero){assert.equal(tab.attrs['aria-disabled'],'true');assert.equal(tab.attrs.href,null);}
  else assert.ok(new URL(tab.attrs.href,'http://test').searchParams.has('view'));
 }
 assert.equal(tabs[0].attrs['aria-current'],'page');
});
