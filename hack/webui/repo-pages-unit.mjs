import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const app=await readFile(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
const source=await readFile(new URL('../../internal/api/ui/run-views.js',import.meta.url),'utf8');
function node(tag,attrs={},...children) {
 return {tag,attrs,children:children.flat(Infinity).filter(x=>x!=null),listeners:{},
  append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;},
  addEventListener(name,fn){this.listeners[name]=fn;},
  get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join('');}};
}
const walk=n=>n&&typeof n==='object'?[n,...n.children.flatMap(walk)]:[];
async function context(count=25,query='') {
 const repos=Array.from({length:count},(_,i)=>({repo:'origin/team/widget-'+String(i+1).padStart(2,'0')})),reads=[];
 const groups=repos.map((r,i)=>({repo:r.repo,counts:{passed:i+1}}));
 const box={URLSearchParams,Date,main:node('main'),h:node,number:String,location:{search:query},history:{replaceState(_a,_b,url){box.location.search=url.slice(url.indexOf('?'));}},
  params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null)).toString(),upstreamURL:x=>x,
  replace:(n,c)=>n.replaceChildren(...c),visibleRepo:()=>true,shortNames:n=>new Map(n.map(r=>[r,r.split('/').at(-1)])),
  listFilterBar:(_v,t)=>t,filterWorkspace:(_b,rows,side)=>node('section',{},...rows,side),viewTabs:()=>node('tabs'),empty:()=>node('empty'),copy:{filteredRuns:[]},repoAttention:()=>null,
  get:async path=>{reads.push(path);const q=new URLSearchParams(path.split('?')[1]);return path.startsWith('/api/runs/counts')?{server_time:'2026-12-16T12:00:00Z',repositories:groups,views:{passed:groups,failed:[],held:[]}}:{repositories:q.has('repo')?repos.filter(r=>r.repo.endsWith('/'+q.get('repo'))||r.repo===q.get('repo')):repos};},
  upstreamRuns:async()=>{reads.push('runs');return {runs:[],total:0};}};
 box.upstreamParams=box.params;vm.createContext(box);
 vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);vm.runInContext(source,box);
 const view={controller:new AbortController()};box.route=()=>{box.reading=view.read();};await box.runsScreen(view);await view.read();
 const side=()=>walk(box.main).find(n=>n.attrs.class?.includes('run-side'));
 const rows=()=>side().children.filter(n=>n.attrs['data-repo']);
 const pager=()=>side().children.find(n=>n.attrs.class==='pages');
 const turn=index=>{const p=pager(),link=p.children[index];assert.equal(link.tag,'a');const event={target:{closest:()=>({hash:link.attrs.href,getAttribute:key=>link.attrs[key]})},preventDefault(){this.defaultPrevented=true;}};p.listeners.click(event);assert.equal(event.defaultPrevented,true);};
 return {box,view,repos,reads,side,rows,pager,turn};
}
test('repository pages bound rows, preserve order/counts and turn without reads',async()=>{
 const c=await context();
 assert.equal(c.rows().length,10);assert.equal(c.pager().children[0].textContent,'1-10 of 25');
 assert.deepEqual(c.rows().map(n=>n.attrs['data-repo']),c.repos.slice(0,10).map(r=>r.repo));
 const reads=c.reads.length;c.turn(2);
 assert.equal(c.pager().children[0].textContent,'11-20 of 25');assert.equal(c.reads.length,reads);
 assert.deepEqual(c.rows().map(n=>n.children[1].textContent),Array.from({length:10},(_,i)=>String(i+11)));
 await c.view.read();assert.equal(c.pager().children[0].textContent,'11-20 of 25');
 c.turn(2);assert.equal(c.rows().length,5);assert.equal(c.pager().children[0].textContent,'21-25 of 25');assert.equal(c.pager().children[2].attrs['aria-disabled'],'true');
 c.turn(1);c.turn(1);assert.equal(c.pager().children[0].textContent,'1-10 of 25');assert.equal(c.pager().children[1].attrs['aria-disabled'],'true');
 c.turn(2);c.turn(2);c.repos.splice(11);c.view.discovery=null;await c.view.read();
 assert.equal(c.pager().children[0].textContent,'11-11 of 11');assert.equal(c.rows().length,1);
});
test('selected repository opens its page and survives reads and additional choices there',async()=>{
 for(const selected of ['origin/team/widget-14','widget-14']) {
  const c=await context(25,'?repos='+selected);assert.equal(c.pager().children[0].textContent,'11-20 of 25');
  assert.equal(c.rows().find(n=>n.attrs['aria-pressed']==='true').attrs['data-repo'],'origin/team/widget-14');
  await c.view.read();assert.equal(c.pager().children[0].textContent,'11-20 of 25');
 }
 const c=await context();c.turn(2);const row=c.rows()[3];row.attrs.onclick({target:{closest:()=>null},currentTarget:{focus(){}}});await c.box.reading;
 assert.equal(c.pager().children[0].textContent,'11-20 of 25');await c.view.read();assert.equal(c.pager().children[0].textContent,'11-20 of 25');
 c.box.location.search='?repos=origin/team/widget-03,origin/team/widget-14';await c.view.read();assert.equal(c.pager().children[0].textContent,'11-20 of 25');
 c.box.visibleRepo=()=>false;await c.view.read();assert.equal(c.rows().length,0);assert.equal(c.pager(),undefined);
});
test('ten or fewer repositories need no pager',async()=>{
 for(const count of [0,1,10]) {const c=await context(count);assert.equal(c.rows().length,count);assert.equal(c.pager(),undefined);}
});
