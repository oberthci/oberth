import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=async name=>readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat(Infinity).filter(n=>n!=null)});
const text=n=>typeof n==='object'?n.children.map(text).join(''):String(n);
const nodes=n=>typeof n==='object'?[n,...n.children.flatMap(nodes)]:[];
test('Status durations share the run formatter for totals and repositories, preserving other numbers',async()=>{
 const box={window:{},h,time:String};vm.createContext(box);
 const app=await source('app.js');vm.runInContext(app.match(/^function countText.*$/m)[0],box);vm.runInContext(app.slice(app.indexOf('function duration('),app.indexOf('function clock(')),box);
 vm.runInContext(await source('status.js'),box);
 for(const [seconds,minutes,pickup,run] of [[null,null,'unknown','unknown'],[0,0,'0s','0s'],[7.1622517844999996,2.1386021323833333,'7s','2m 8s'],[59.99,60,'59s','1h 0m'],[60.9,.5,'1m 0s','30s']]){
  const counts={window_run_count:4,run_count:4,exec_sessions:12,median_exec_sessions_per_run:1.5,hold_to_resume_seconds:seconds,median_run_minutes:minutes,top_exec_runs:[{id:'1234567890abcdef',repo:'origin/team/api',count:10,share_percent:83.333}]};
  const panel=h('div',{},box.holdStatsRows({totals:counts,repositories:[{...counts,repo:'origin/team/api'}]}));
  const rows=nodes(panel).filter(n=>n.attrs?.class?.split(' ').includes('setting-row'));
  for(const [label,want] of [['Median hold to resume',pickup],['Median unassisted run',run],['Median execs/run','1.5'],['Exec sessions','12']])assert.deepEqual(rows.filter(n=>text(n.children[0])===label).map(n=>text(n.children[1])),[want,want]);
  assert.match(text(panel),/10 \(83\.3%\)/);
 }
});
test('Status statistics read the run or time range the page address names, else the last 24h',async()=>{
 const box={window:{},h,time:String,URLSearchParams};vm.createContext(box);
 vm.runInContext(await source('status.js'),box);
 for(const [search,args,label] of [['',{since:'24h'},'last 24h'],['?since=7d',{since:'7d'},'7d'],
  ['?since=2026-12-18T00:00:00Z/2026-12-18T06:00:00Z',{since:'2026-12-18T00:00:00Z/2026-12-18T06:00:00Z'},'2026-12-18T00:00:00Z/2026-12-18T06:00:00Z'],
  ['?run=f17148a7c0de0000&since=7d',{run:'f17148a7c0de0000'},'run f17148a7c0de']]){
  assert.deepEqual(JSON.parse(JSON.stringify(box.holdStatsSelection(search))),{args,label},search);
 }
});

test('Status submits the selected run, time range and planted filter to the server',async()=>{
 const values=new Map([['id',' abcdef12 '],['since','2026-12-17T00:00:00Z'],['until','2026-12-19T13:00:00Z'],['exclude_planted','on']]);
 const box={window:{},h,FormData:function(){return values}};vm.createContext(box);
 vm.runInContext(await source('status.js'),box);
 let query;
 const form=box.holdStatsFilter(value=>{query=value});
 let prevented=false;
 form.attrs.onsubmit({preventDefault(){prevented=true}});
 assert.equal(prevented,true);
 assert.deepEqual({...query},{id:'abcdef12',since:'2026-12-17T00:00:00Z',until:'2026-12-19T13:00:00Z',exclude_planted:true});
 values.set('since','');
 form.attrs.onsubmit({preventDefault(){}});
 assert.equal(Object.hasOwn(query,'since'),false);
});
