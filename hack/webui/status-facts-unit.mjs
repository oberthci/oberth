import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
class Node {
 constructor(tag){this.tag=tag;this.attrs={};this.children=[];}
 setAttribute(key,value){this.attrs[key]=value;}
 getAttribute(key){return this.attrs[key];}
 get href(){return this.attrs.href;}
 set href(value){this.attrs.href=value;}
 addEventListener(){}
 append(...nodes){this.children.push(...nodes.flat(Infinity));}
 replaceChildren(...nodes){this.children=[];this.append(...nodes);}
 get textContent(){return this.children.map(node=>typeof node==='object'?node.textContent:String(node)).join('');}
}
const source=async name=>readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
async function facts(shared=false, stats){
 const main=new Node('main'),signal={aborted:false};
 const box={URL,URLSearchParams,Date,window:{},number:String,time:String,detail:()=>null,refresh(){},location:{href:'http://test/status?upstreams=mirror'},document:{querySelector:selector=>selector==='#main'?main:new Node('div'),createElement:tag=>new Node(tag)},get:async path=>path.startsWith('/api/status')?{version:'1',settings:[]}:path.startsWith('/api/repos')?{repositories:[{},{}],upstreams:[]}:path.startsWith('/api/issues')?{agents:{count:7}}:{server_time:'2026-12-09T12:00:00Z',passed:4,failed:1,queued:0,running:0,cancelled:0},call:async()=>stats??({totals:{window_run_count:0,run_count:0,resumes:0,resumed_passed_runs:0,steps_continued:0}})};
 vm.createContext(box);
 const app=await source('app.js');vm.runInContext(app.match(/^function countText.*$/m)[0],box);vm.runInContext(app.slice(0,app.indexOf('function button(')),box);
 for(const name of ['upstreams.js','issue-data.js','milestones.js','issue-views.js','status.js'])vm.runInContext(await source(name),box);
 vm.runInContext('upstreamSelection=["mirror"]',box);
 if(shared)vm.runInContext('milestoneAgents=agents=>h("a",{href:"/agents?view=online"},String(agents.online-1)+" active agents")',box);
 const view={controller:{signal}};box.statusScreen(view);await view.read();
 const nodes=node=>node instanceof Node?[node,...node.children.flatMap(nodes)]:[];
 return stats?nodes(main):nodes(main).filter(node=>node.attrs.class?.split(' ').includes('page-fact'));
}
test('Status fact homes explicitly select every upstream despite a hidden selection',async()=>{
 for(const fact of await facts())for(const link of fact.children[1].children.filter(node=>node?.tag==='a'))assert.equal(new URL(link.href,'http://test').searchParams.get('upstreams'),'*',fact.textContent);
});
test('Runs today total stays unlinked while the matching failed count links home',async()=>{
 const fact=(await facts()).find(node=>node.children[0].textContent==='Runs today');
 const links=fact.children[1].children.filter(node=>node?.tag==='a');
 assert.equal(links.length,1);assert.equal(new URL(links[0].href,'http://test').searchParams.get('view'),'failed');assert.equal(links[0].textContent,'1 failed');assert.equal(fact.children[1].textContent,'5, 1 failed');
});
test('Status preserves the shared agents renderer count and wording',async()=>{
 const fact=(await facts(true)).find(node=>node.children[1].textContent==='6 active agents');
 assert.equal(fact.children[1].textContent,'6 active agents');
 assert.equal(new URL(fact.children[1].children[0].href,'http://test').pathname,'/agents');
});

test('Status labels the shared online count once',async()=>{
 const rows=await facts();
 assert.deepEqual(rows.map(node=>node.children[0].textContent),['Version','Repositories','Runs today','Agents']);
 assert.equal(rows.find(node=>node.children[0].textContent==='Agents').children[1].textContent,'7 agents online');
});

test('Repositories uses its fact label instead of repeating visible in the value',async()=>{
 const fact=(await facts()).find(node=>node.children[0].textContent==='Repositories');
 assert.equal(fact.children[1].textContent,'2, 0 upstreams');
 assert.equal(fact.children[1].children.find(node=>node?.tag==='a').textContent,'2');
});

test('Status titles describe scalar and node facts without stringifying array facts',async()=>{
 const rows=await facts();
 for(const name of ['Repositories','Runs today']){
  const value=rows.find(node=>node.children[0].textContent===name).children[1];
  assert.equal(value.attrs.title,undefined,name+' array must not become a title');
 }
 for(const name of ['Version','Agents']){
  const value=rows.find(node=>node.children[0].textContent===name).children[1];
  assert.equal(value.attrs.title,value.textContent,name+' title must match its visible value');
 }
});

import {statusFacts} from './status-facts.mjs';
const fact={text:'1',title:'1',visible:true,ellipsis:false,whole:true,client:100,scroll:10,height:22,scrollHeight:22,rowHeight:37,beside:true,stacked:false,titleRequired:true,font:12,line:22,textHeight:14,labelWhole:true};
test('Status fact title must retain the whole displayed value',async()=>{
 for(const title of ['', 'different'])await assert.rejects(statusFacts({evaluate:async()=>Array.from({length:4},()=>({...fact,title}))},{width:320}),/readable whole/);
});
test('whole one-line Status facts retain matching titles',async()=>{
 const facts=await statusFacts({evaluate:async()=>Array.from({length:4},()=>({...fact}))},{width:320});assert.equal(facts[0].title,facts[0].text);
});

test('Status uses the server window and assisted cohorts at every scope',async()=>{
 const totals={window_run_count:10,run_count:4,resumes:0,resumed_passed_runs:0,steps_continued:0};
 const nodes=await facts(false,{totals,repositories:[{...totals,repo:'origin/team/api',window_run_count:7,run_count:3}]});
 assert.match(nodes.find(node=>node.tag==='summary'&&node.textContent.includes('Fix-resume')).textContent,/10 runs/);
 const rows=nodes.filter(node=>node.attrs.class?.split(' ').includes('setting-row'));
 for(const [label,want] of [['Totals',['10 runs']],['origin/team/api',['7 runs']],['Assisted runs',['4','3']]]){
  assert.deepEqual(rows.filter(node=>node.children[0].textContent===label).map(node=>node.children[1].textContent),want);
 }
});
