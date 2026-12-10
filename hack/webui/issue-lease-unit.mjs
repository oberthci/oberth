import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
function element(tag,attrs={}) {return {tag,attrs,children:[],style:{setProperty(k,v){this[k]=v;}},get firstChild(){return this.children[0]},setAttribute(key,value){this.attrs[key]=value},addEventListener(){},append(...nodes){this.children.push(...nodes)},replaceChildren(...nodes){this.children=nodes},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join('')}};}
const glyph={cloneNode:()=>({...element('svg'),querySelector:()=>({setAttribute(){}})})};
const box={URLSearchParams,upstreamURL:path=>path,document:{createElement:element,querySelector:()=>({content:{firstElementChild:glyph}})},main:element('main'),location:{search:'?working=true'},fullTime:x=>x,
 params:values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString(),replace:(node,children)=>node.replaceChildren(...children),button:()=>element('button'),get:async()=>({}),empty:()=>element('empty'),hasViewFilters:()=>true,copy:{}};
box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;vm.createContext(box);
const source=name=>readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function h('),app.indexOf('\nfunction detail(')),box);
vm.runInContext(app.slice(app.indexOf('function time('),app.indexOf('function fullTimes(')),box);
for(const name of ['issue-data.js','issue-views.js','issues.js','milestones.js'])vm.runInContext(await source(name),box);
const now=Date.now(),lock={agent:'lane-1',host:'node',owner:'shared',expires_at:new Date(now-60000).toISOString(),run_live:true,run_id:'abcdef012345',run_state:'held'};
const issue=box.workspaceIssue({id:1,title:'Task',state:'open',updated_at:new Date(now).toISOString(),lock});
const worker=box.issueWorker(issue,now);
assert(worker.textContent.includes('lane-1')&&worker.textContent.includes('node')&&worker.textContent.includes('abcdef01 held')&&worker.textContent.includes('live run'));
assert(worker.attrs.title.includes('abcdef012345')&&worker.attrs.title.includes('unverified'));
assert.equal(box.lockLine(issue,now).children[0].textContent,worker.textContent);
for(const worker of [
 {last_worker:{agent:'previous',host:'builder',expires_at:new Date(now-120000).toISOString()}},
 {lock:{agent:'previous',host:'builder',ended_at:new Date(now-120000).toISOString()}},
]) {
 const holder=box.issueWorker(worker,now);
 assert.equal(holder.textContent,'was previous@builder, 2m');
 assert.equal(holder.attrs.title,holder.textContent,'ended holders must disclose their full text');
 assert.equal(box.lockLine(worker,now).children[0].attrs.title,holder.textContent);
}
assert.equal(box.issueWorker({},now).textContent,'-');
const prior=box.workspaceIssue({id:2,title:'Prior',state:'open',updated_at:new Date(now).toISOString(),last_worker:{agent:'previous',expires_at:new Date(now-120000).toISOString()}});
assert.equal(box.issueRow(prior,'',now).children[4].textContent,'was previous, 2m');
assert.equal(box.issueRow(prior,'',now).children[4].children[0].attrs.title,'was previous, 2m');
const side=element('aside'),picker=element('select'),page={milestones:[{id:7,title:'Live',state:'open',counts:{working:1,views:{working:1},agents:1}},{id:8,title:'Idle',state:'open',counts:{working:0,agents:0}}],unassigned:{working:0,agents:0}};
box.paintMilestones(side,picker,page,{view:'working'});
assert(side.textContent.includes('1 agent')&&!side.textContent.includes('1 · 1 agents')&&!side.textContent.includes('Idle')&&!side.textContent.includes('No milestone'));
for(const agents of [0,1,2]) {
 page.milestones[0].counts={working:3,agents,open:4,views:{working:3,blocked:2,idle:1}};
 box.paintMilestones(side,picker,page,{view:'working'});
 assert.equal(side.children[2].children[1].textContent,agents+(agents===1?' agent':' agents'));
 assert(side.children[2].attrs.title.endsWith(agents+(agents===1?' agent':' agents')));
 for(const [view,count] of [['all','4'],['blocked','2'],['idle','1']]) {
  box.paintMilestones(side,picker,page,{view});
  assert.equal(side.children[2].children[1].textContent,count,'other milestone views retain issue counts');
 }
}
page.milestones[0].counts.landed=null;
box.paintMilestones(side,picker,page,{view:'merged',milestone:'7'});
assert.equal(side.children.find(row=>row.attrs['aria-current']==='true').children[1].textContent,'?');
box.paintMilestones(side,picker,page,{view:'working',hideIdle:'false'});
assert(side.textContent.includes('Idle')&&side.textContent.includes('No milestone'));
console.log('Lease worker: label, host, linked run, time and released holder passed.');
