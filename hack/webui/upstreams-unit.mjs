import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';

const source=await readFile(new URL('../../internal/api/ui/upstreams.js',import.meta.url),'utf8');
const box={URLSearchParams,document:{querySelector(){return {};}}};
vm.createContext(box);vm.runInContext(source,box);
const evaluate=program=>JSON.parse(JSON.stringify(vm.runInContext(program,box)));
// Unknown, duplicate and empty selections cannot broaden a filter. Global
// issues stay global; a repository's canonical name carries its upstream.
assert.deepEqual(evaluate(`parseUpstreams('mirror,origin,origin')`),['mirror','origin']);
assert.deepEqual(evaluate(`parseUpstreams('')`),[]);
assert.equal(evaluate(`parseUpstreams('*')`),null);
assert.deepEqual(evaluate(`upstreamSelection=['origin'];['origin/team/api','mirror/tools/cli'].map(visibleRepo)`),[true,false]);
assert.deepEqual(evaluate(`[{repo:'mirror/tools/cli',upstream:'origin'},{repo:'',upstream:'origin'},{repo:'',upstream:''}].map(visibleIssue)`),[false,true,true]);
assert.deepEqual(evaluate(`upstreamSelection=[];[{repo:'origin/team/api'},{upstream:'origin'},{upstream:'global'},{}].map(visibleIssue)`),[false,false,true,true]);
// More than 32 selected upstreams use client filtering instead of exceeding
// the existing API argument bound. Its cursor survives an empty visible page.
box.params=query=>new URLSearchParams(Object.entries(query).filter(([,value])=>value!==undefined&&value!==null&&value!=="")).toString();
const reads=[];box.get=async path=>{reads.push(path);return {runs:[{repo:'hidden/team/api'}],next_cursor:'older'};};
const many=await vm.runInContext(`upstreamNames=Array.from({length:33},(_,index)=>'source'+index);upstreamSelection=upstreamNames;upstreamRuns({limit:50},{aborted:false})`,box);
assert.equal(new URLSearchParams(reads[0].split('?')[1]).has('upstreams'),false);
assert.equal(many.runs.length,0);assert.equal(many.next_cursor,'older');
// Issues use the existing bounded server reads for every selection.
// A cursor-bearing reply must never trigger background history reads.
for (const selection of [null, ['mirror'], [], ['empty','mirror','origin']]) {
 reads.length=0;
 box.get=async path=>{reads.push(path);return {issues:[{id:10000}],next_before:9950,total:10000,counts:{open:10000}};};
 vm.runInContext('upstreamSelection='+JSON.stringify(selection),box);
 const choice={state:'closed',work_status:'review',label:'regression',query:'flaky',before:9950};
 box.choice=choice;
 await vm.runInContext('upstreamIssues(choice,{aborted:false})',box);
 assert.equal(reads.length,1);
 let url=new URL(reads[0],'https://oberth.invalid');
 assert.equal(url.pathname,'/api/issues');
 assert.equal(url.searchParams.get('upstreams'),selection===null?null:selection.join(','));
 for (const [key,value] of Object.entries(choice)) assert.equal(url.searchParams.get(key),String(value));
 assert.equal(url.searchParams.get('limit'),'50');

}

// Paint only the disclosure state: keep its SVG and the menu untouched.
const glyph={textContent:'glyph',setAttribute(name,value){this[name]=value;}};
const count={textContent:'',hidden:true};
const paint=vm.createContext({document:{querySelector:selector=>selector==='#upstream-count'?count:glyph}});
vm.runInContext(source,paint);
for(const [selection,label,badge,hidden] of [[null,'all','',true],[[],'none','0',false],[['origin'],'1','1',false]]) {
 paint.selection=selection;vm.runInContext('upstreamSelection=selection;paintUpstreams()',paint);
 assert.equal(glyph.textContent,'glyph');assert.equal(glyph['aria-label'],'Upstreams: '+label);assert.equal(glyph.title,glyph['aria-label']);
 assert.equal(count.textContent,badge);assert.equal(count.hidden,hidden);
}

// Selecting every discovered name is still all: the disclosure has no count.
const names=['empty','mirror','origin'];
const inputs=names.map(key=>({dataset:{key},parentElement:{lastChild:{},setAttribute(name,value){this[name]=value;}}}));
const menu={hidden:true,childNodes:[{}],querySelectorAll:()=>inputs};
const allPaint=vm.createContext({document:{querySelector:selector=>selector==='#upstream-count'?count:selector==='#upstream-options'?menu:glyph},number:String,names});
vm.runInContext(source,allPaint);
vm.runInContext('upstreamNames=names;upstreamSelection=[...names];paintUpstreams()',allPaint);
assert.equal(count.hidden,true);assert.equal(glyph.title,'Upstreams: all');
vm.runInContext('upstreamSelection=["origin"];paintUpstreams()',allPaint);
assert.equal(count.hidden,false);assert.equal(count.textContent,'1');assert.equal(glyph.title,'Upstreams: 1');
assert.deepEqual(inputs.map(input=>input.checked),[false,false,true]);
assert.ok(inputs.every(input=>input.parentElement.title===input.parentElement.lastChild.textContent&&input.parentElement['aria-label']===input.parentElement.title&&input.parentElement.lastChild.title===input.parentElement.title));
console.log('Upstream unit assertions passed.');

// A panel cursor belongs to the upstream selection that produced it.
for(const direction of ['before','after']) {
 const navigation={URL,URLSearchParams,document:{querySelector(){return {}; }},location:{href:'http://example.test/issues?upstreams=*&milestone_'+direction+'=321&'+direction+'=800&milestone_query=stage&view=review'},history:{pushState(_s,_t,path){navigation.location.href=new URL(path,navigation.location.href).href;}},route(){}};
 vm.createContext(navigation);vm.runInContext(source,navigation);
 navigation.chooseUpstreams(['mirror']);
 const query=new URL(navigation.location.href).searchParams;
 assert.equal(query.has('milestone_'+direction),false);assert.equal(query.has(direction),false);
 assert.equal(query.get('upstreams'),'mirror');assert.equal(query.get('milestone_query'),'stage');assert.equal(query.get('view'),'review');
}
