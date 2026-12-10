import {readFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=async name=>readFile(process.env.POLISH_UI_DIR?resolve(process.env.POLISH_UI_DIR,name):new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(n=>n!=null),style:{setProperty(k,v){this[k]=v;}},append(n){this.children.push(n);},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:n).join('');},set textContent(value){this.children=[value];}});
const box={h,Date,fullTime:at=>new Date(at).toString(),time:(at,attrs,now)=>h('time',{...attrs,datetime:at,title:new Date(at).toString()},'2h ago')};vm.createContext(box);
box.params=values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString();
const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function time('),app.indexOf('function refName(')),box);
vm.runInContext(app.slice(app.indexOf('function state('),app.indexOf('setInterval(')),box);
box.assistMark=()=>h('span');
for(const name of ['issues.js','milestones.js','status-glossary.js','issue-views.js'])vm.runInContext(await source(name),box);
test('all shared counts use plain digits, including fractions and tab badges',()=>{
 for(const n of [0,5,2056,12345,1234567,1000000000])assert.equal(vm.runInContext(`number(${n})`,box),String(n));
 assert.equal(box.milestoneCount({open:2046,closed:10,released:2007}),'2017/2056');
});
test('done counts released and closed once; breakdown omits zeros and empty text',()=>{
 assert.equal(box.milestoneCount({open:27,closed:0,released:2,landed:3}),'2/27');
 assert.equal(box.milestoneBreakdown({closed:1,released:2,landed:3,todo:0}),'3 landed · 2 released · 1 closed');
 assert.equal(box.milestoneBreakdown({}), '');
 assert.equal(box.milestoneCount({open:27,released:null,landed:null}),'?/27');
 assert.deepEqual(box.milestoneBar({open:27,closed:1,released:2,landed:3,review:4,active:5}).children.map(n=>n.attrs.class),['segment-closed','segment-released','segment-landed','segment-review','segment-active']);
});
test('last activity is neutral, compact and local with an offset for every issue',()=>{
 const now=Date.parse('2026-11-16T20:22:00Z');
 for(const stale of [false,true])for(const [hours,age] of [[26,'26h ago'],[48,'2d ago']]){
  const at=new Date(now-hours*3600000).toISOString(),node=box.touched({updated_at:at,stale},now,true);
  assert.equal(node.textContent,age);assert.equal(node.attrs.class,'touched');assert.match(node.attrs.title,/GMT[+-]\d{4}/);
 }
 const at=new Date(now-26*3600000).toISOString(),stamp=box.touched({updated_at:at},now);
 Object.assign(stamp,{dateTime:at,dataset:{compact:'true'}});
 box.document={querySelectorAll:selector=>selector==='time[datetime]'?[stamp]:[]};
 const prior=box.Date;try{box.Date=class extends Date {static now(){return now+3600000;}};box.refreshTimes();}finally{box.Date=prior;}
 assert.equal(stamp.textContent,'27h ago');
 assert.equal(box.issueViewColumns('all').at(-1)[0],'Last activity');
 assert.equal(box.issueViewColumns('idle').at(-1)[0],'Last activity');
});
test('status descriptions are short, plain and row pills contain no info buttons',()=>{
 const glossary=vm.runInContext('statusGlossary',box);
 for(const [key,text] of Object.entries(glossary)){
  assert.ok(text.length<=116,key+' too long');assert.doesNotMatch(text,/\b(stale|lease|work status|freshness|claim)\b/i,key);
 }
 box.statusInfo=()=>{throw new Error('row pill added an info button');};
 for(const word of ['active','working','review','waiting','blocked','landed','released','merged','idle','todo']){
  const pill=box.workChip(word);assert.ok(pill.attrs.title.length>12,word+' needs a plain explanation');
 }
 for(const word of ['held','cancelled','abandoned'])assert.ok(box.state(word).attrs.title.length>12);
});
test('milestone selections toggle independently, clear cursors and exclude overlapping parent scopes',()=>{
 const milestones=[{id:1,state:'open'},{id:2,milestone:1,state:'open'},{id:3,state:'open'}];
 const selected=ids=>new URL(box.milestoneSelection({view:'review',milestone:'2',before:42,repo:'origin/team/api'},ids,milestones),'http://test').searchParams;
 assert.equal(selected(['2','3']).get('milestones'),'2,3');assert.equal(selected(['1','2','3']).get('milestones'),'1,3');
 assert.equal(selected(['2','none']).get('milestones'),'2,none');
 for(const ids of [[],['2'],['2','3']]){const q=selected(ids);assert.equal(q.get('view'),'review');assert.equal(q.get('repo'),'origin/team/api');assert.equal(q.has('before'),false);}
 assert.equal(selected([]).has('milestone'),false);
});
// Production read fan-in uses existing single-milestone API queries and bounded pages.
vm.runInContext(await source('issue-data.js'),box);
test('multiple disjoint milestone pages keep totals, view counts and both paging directions',async()=>{
 const rows=[...Array(123)].map((_,i)=>({id:200-i,milestone:i%2?2:3})),reads=[];
 box.upstreamIssues=async q=>{
  reads.push(q);const selected=rows.filter(i=>i.milestone===Number(q.milestone));let issues=selected.filter(i=>(!q.before||i.id<q.before)&&(!q.after||i.id>q.after));
  issues=q.after?issues.slice(-q.limit):issues.slice(0,q.limit);
  return {issues,total:selected.length,offset:issues.length?selected.findIndex(i=>i.id===issues[0].id):0,counts:{open:selected.length,views:{review:selected.length},landed:null},workspace:{milestones:[]}};
 };
 for(const choice of [{},{before:151},{after:100}]){
  reads.length=0;const page=await box.readIssuePage({milestones:'2,3',view:'review',limit:50,...choice},{},true);
  let wanted=rows.filter(i=>(!choice.before||i.id<choice.before)&&(!choice.after||i.id>choice.after));wanted=choice.after?wanted.slice(-50):wanted.slice(0,50);
  assert.deepEqual(Array.from(page.issues,i=>i.id),wanted.map(i=>i.id));assert.equal(page.total,123);assert.equal(page.offset,rows.findIndex(i=>i.id===wanted[0].id));
  assert.equal(page.counts.views.review,123);assert.equal(page.counts.landed,null);
  assert.equal(Boolean(page.next_after),page.offset>0);assert.equal(Boolean(page.next_before),page.offset+page.issues.length<123);
  assert.equal(reads.length,2);assert.ok(reads.every(q=>q.limit===50&&!q.milestones));assert.equal(reads.filter(q=>q.workspace).length,1);
 }
});

test('clicking a child replaces its selected parent without overlapping counts',()=>{
 const milestones=[{id:1,state:'open'},{id:2,milestone:1,state:'open'},{id:3,state:'open'}];
 const query=new URL(box.milestoneSelection({view:'all',milestone:'1'},['1','2'],milestones),'http://test').searchParams;
 assert.equal(query.get('milestone'),'2');assert.equal(query.has('milestones'),false);
});
test('selected milestone requests start together and share cancellation',async()=>{
 const reads=[],releases=[],signals=[],signal={};
 box.upstreamIssues=(q,s)=>{reads.push(q);signals.push(s);return new Promise(resolve=>releases.push(()=>resolve({issues:[],total:0,offset:0,counts:{}})));};
 const pending=box.readIssuePage({milestones:'2,3',limit:50},signal,true);
 try {assert.equal(reads.length,2,'both requests must start before either completes');assert.equal(reads.filter(q=>q.workspace).length,1);assert.ok(signals.every(s=>s===signal));}
 finally {for(const release of releases)release();}
 // A serial implementation has not started the second request yet; do not await it after a failed assertion.
 await pending;
});
test('assisted help says its pass is not evidence',()=>{
 assert.match(vm.runInContext('statusGlossary.assisted',box),/pass.*does not count as evidence/);
});
