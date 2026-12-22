import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const h = (tag, attrs = {}, ...items) => ({
 tag, attrs, children:items.flat(Infinity).filter(x=>x!=null && x!==false),
 get firstElementChild() { return this.children[0]; },
 contains: () => false,
 get textContent() { return this.children.map(x=>typeof x==='object'?x.textContent:x).join(''); },
 set textContent(value) { this.children = [value]; },
 append(...nodes){ this.children.push(...nodes); },
 replaceChildren(...nodes) { this.children = nodes.filter(x=>x!=null); },
 querySelector:()=>null
});
const walk=node=>node?.attrs?[node,...node.children.flatMap(walk)]:[];
async function context() {
 const reads=[];
 const box={h, window:{}, location:{search:''}, Date, performance, URLSearchParams, document:{createTextNode:data=>({data,get textContent(){return this.data;}})}, setTimeout, clearTimeout, upstreamSelection:['mirror'], main:h('main'),
  countText:(count,noun)=>count+' '+noun+(count===1?'':'s'), fmt:String,
  cellText:(value)=>h('span',{title:value},value), detail:value=>value?h('details',{},value):null,
  replace:(parent,children)=>parent.replaceChildren(...children),
  get:async path=>{
   reads.push(new URL(path,'http://example.test'));
   if(path==='/api/status') return {version:'v0.1.0',detail:'Store diagnostic',parts:[{name:'Store',ready:false,display_reason:'Error',remedy:'Open the store log.'}],settings:[{name:'second',value:'default',source:'default'},{name:'third',value:'3',source:'cluster'},{name:'first',value:'chosen',source:'chosen'}]};
   if(path.startsWith('/api/runs?')) return {total:23,counts:{views:{'failed-today':3,'passed-today':12}}};
   if(path.startsWith('/api/repos')) return {repositories:[{}],upstreams:[{},{}]};
   if(path.startsWith('/api/issues')) return {agents:{count:3,rows:[{issues:[1,2]},{issues:[]},{issues:null}]}};
   throw Error(path);
  }};
 vm.createContext(box);
 const app = await uiSource('app.js');
 vm.runInContext(app.slice(app.indexOf('function nextLocalMidnight('),app.indexOf('function countdownText(')),box);
 for(const file of ['list-filter.js','page-read.js','status.js'])vm.runInContext(await uiSource(file),box);
 return {box,reads};
}
test('Status counts one upstream as one upstream',async()=>{
 const {box}=await context(),view={controller:new AbortController()},get=box.get;
 box.get=async path=>path.startsWith('/api/repos')?{repositories:[{}],upstreams:[{}]}:get(path);
 box.statusScreen(view);await view.read();
 assert.equal(walk(box.main).find(n=>n.children[0]?.textContent==='Repositories').children[1].textContent,'1, 1 upstream');
});
test('Runs today counts and links to the same local-midnight failed view', async()=>{
 const {box,reads}=await context(),view={controller:new AbortController()};
 box.statusScreen(view);await view.read();
 const run = walk(box.main).find(n=>n.attrs['data-key']==='runs');
 assert.equal(run.textContent,'3 failed');
 assert.equal(new URL(run.attrs.href,'http://example.test').searchParams.get('q'),'is:failed-today upstream:*');
 const runReads=reads.filter(url=>url.pathname==='/api/runs');
 assert.deepEqual(runReads.map(url=>url.searchParams.get('view')),['all','failed-today']);
 assert.ok(runReads.every(url=>url.searchParams.get('since')===box.localMidnight()&&url.searchParams.get('limit')==='1'));
 const request=runReads[1];
 assert.equal(request.searchParams.get('view'),'failed-today');
 assert.equal(request.searchParams.get('since'),box.localMidnight());
 assert.deepEqual(reads.filter(url=>url.pathname.startsWith('/api/runs')).map(url=>url.pathname),['/api/runs','/api/runs']);
 assert.equal(request.searchParams.has('upstreams'),false);
 assert.equal(walk(box.main).find(n=>n.children[0]?.textContent==='Runs today').children[1].textContent,'23, 3 failed');
});
test('Status shows counted agents and repositories, configuration sources and the whole service remedy',async()=>{
 const {box}=await context(),view={controller:new AbortController()};
 box.statusScreen(view);await view.read();
 const nodes=walk(box.main);
 // Roster issue associations can be a booking hint before the agent claims an issue.
 assert.equal(nodes.find(n=>n.attrs['data-key']==='issues').textContent,'3 agents online');
 // The server owns the tab priority default, so the tab In progress opened from here shows every priority (#2641).
 assert.equal(new URL(nodes.find(n=>n.attrs['data-key']==='issues').attrs.href,'http://example.test').searchParams.get('q'),'is:open upstream:*');
 assert.equal(nodes.find(n=>n.children[0]?.textContent==='Repositories').children[1].textContent,'1, 2 upstreams');
 assert.deepEqual(nodes.filter(n=>n.attrs.class==='cfg cfgrow').map(row=>[row.children[0].textContent,row.children[2].textContent]),[['first','set'],['second','default'],['third','observed']]);
 assert.equal(nodes.find(n=>n.attrs.class==='part-remedy').textContent,'Open the store log.');
 assert.equal(nodes.find(n=>n.tag==='details').textContent,'Store diagnostic');
});
test('Status rereads the agent count on the page expiry clock without an event',async()=>{
 const {box,reads}=await context(),view={controller:new AbortController()};
 let now=0;
 box.performance={now:()=>now};
 box.AbortSignal=AbortSignal;
 box.document.hidden=false;
 box.updateReloadLinks=()=>{};
 box.trouble=error=>{throw error;};
 const issues=await uiSource('issues.js');
 vm.runInContext(issues.slice(issues.indexOf('function issueLeaseCountdown('),issues.indexOf('function holder(')),box);
 const get=box.get, expires=40_250;
 box.get=async path=>{
  if(!path.startsWith('/api/issues'))return get(path);
  reads.push(new URL(path,'http://example.test'));
  return {issues:[{id:2}],agents:now<expires?{count:2,next_expiry_s:(expires-now)/1000}:{count:1}};
 };
 const count=()=>walk(box.main).find(node=>node.attrs['data-key']==='issues').textContent;
 box.statusScreen(view);
 await box.refresh(view);
 assert.equal(count(),'2 agents online');
 assert.equal(view.expiries.get('agents')?.at,expires);
 now=30_000;
 await box.refreshExpired(view);
 assert.equal(count(),'2 agents online');
 now=60_000;
 await box.refreshExpired(view);
 assert.equal(count(),'1 agent online','a quiet page rereads when the off-page claim expires');
 assert.equal(view.expiries.has('agents'),false);
 now=90_000;
 await box.refreshExpired(view);
 assert.deepEqual(reads.filter(url=>url.pathname==='/api/issues').map(url=>url.searchParams.get('limit')),['1','1']);
 assert.deepEqual(reads.filter(url=>url.pathname!=='/api/issues').map(url=>url.pathname),['/api/status','/api/repos','/api/runs','/api/runs']);
});

test('Status hides upstream facts when the hidden picker is set to None', async () => {
 const {box,reads}=await context(),view={controller:new AbortController()};
 box.upstreamSelection=[];
 box.statusScreen(view);await view.read();
 assert.deepEqual(walk(box.main).filter(node=>node.attrs.class==='kv page-fact').map(node=>node.children[0].textContent),['Version']);
 assert.deepEqual(reads.map(url=>url.pathname),['/api/status','/api/repos']);
});
