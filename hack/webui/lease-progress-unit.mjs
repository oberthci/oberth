import {uiSource} from '../test-support/ui-source.mjs';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
const reads=[],box={URLSearchParams,Math,readIssuePage:async q=>{reads.push(q);return {issues:[],total:2,offset:0,counts:{working:2,views:{working:2},idle:0}};}};
vm.createContext(box);
vm.runInContext(await readFile(new URL('../../internal/api/ui/issue-views.js',import.meta.url),'utf8'),box);
const tabs=JSON.parse(vm.runInContext('JSON.stringify(issueViews)',box));
assert.deepEqual(tabs,[['all','Open'],['working','Working'],['review','Review'],['blocked','Blocked'],['idle','Idle'],['merged','Merged'],['backlog','Backlog'],['closed','Closed']]);
await box.readIssueView({view:'working'},'working',{aborted:false},0);
assert.equal(reads.length,1,'In progress must use one bounded working read');
assert.equal(reads[0].view,'working','In progress must select live leases');
assert.equal(Object.hasOwn(reads[0],'work_status'),false,'working leases need not have active work_status');
assert.equal(box.issueViewCount({working:2,views:{working:2},idle:0},'working',0),2);
console.log('shipped issue tabs retain lease-backed In progress');

// Metadata and lease rows start together; row-only replies cannot erase workspace data.
function element(tag,attrs={}) {return {tag,attrs,children:[],hasChildNodes(){return this.children.length>0;},remove(){},insertBefore(node,before){this.children.splice(this.children.indexOf(before),0,node);},contains(){return false;},querySelector(){return null;},style:{setProperty(k,v){this[k]=v;}},setAttribute(k,v){this.attrs[k]=v},addEventListener(){},append(...nodes){this.children.push(...nodes)},replaceChildren(...nodes){this.children=nodes},get firstChild(){return this.children[0]}};}
const source=uiSource;
const screen={URLSearchParams,upstreamURL:path=>path,main:element('main'),document:{createElement:element},location:{search:'?view=working&hideIdle=false&returnView=all'},history:{replaceState(){}},
 params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString(),replace:(n,c)=>n.replaceChildren(...c),get:async()=>({}),empty:()=>element('empty')};
screen.statusInfo=()=>null;screen.tabGlossary=()=>null;screen.listFilterBar=(_view,tabs)=>tabs;vm.createContext(screen);
const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function h('),app.indexOf('\nfunction detail(')),screen);
vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),screen);
 for(const name of ['issue-data.js','issue-views.js','issues.js','milestones.js'])vm.runInContext(await source(name),screen);
const requests=[];let finishMetadata;
const metadata=new Promise(resolve=>{finishMetadata=resolve});
screen.upstreamIssues=async q=>{requests.push(q);return q.workspace?metadata:{issues:[],total:0,offset:0,counts:{}}};
const view={controller:new AbortController()};screen.issuesScreen(view);const pending=view.read();
assert.equal(requests.length,2,'lease rows must start before workspace metadata resolves');
assert.equal(requests.filter(q=>q.workspace).length,1,'one workspace aggregate per refresh');
assert.equal(requests[1].view,'working');assert.equal(Object.hasOwn(requests[1],'work_status'),false);
assert(requests.every(q=>!Object.hasOwn(q,'hideIdle')&&!Object.hasOwn(q,'returnView')),'UI-only filters must not reach the API');
finishMetadata({issues:[],total:0,offset:0,counts:{open:7,working:2},workspace:{milestones:[{id:7,title:'Idle retained',state:'open',counts:{}}]},agents:{count:3,by_vendor:{claude:3}}});
await pending;
assert.equal(view.listData.page.counts.working,2);assert.equal(view.listData.page.milestones[0]?.id,7);
assert.equal(view.listData.page.presence.online,3);assert.equal(view.listData.choice.hideIdle,undefined);
console.log('lease refresh starts rows with metadata and retains workspace counts');
