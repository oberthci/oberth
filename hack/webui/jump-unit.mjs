import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={URLSearchParams,location:{search:'?view=all&upstreams=origin'},visibleRepo:r=>r.startsWith('origin/'),params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString()};vm.createContext(box);
for(const name of ['issue-data.js','issue-views.js','jump.js'])vm.runInContext(await readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8'),box);
const view={jumpData:{choice:{view:'all',milestone:5,repo:'origin/team/api',label:'ready',before:9},page:{milestones:[{id:2,title:'G11'},{id:1,title:'G2'},{id:3,title:'G1'}],issues:Array.from({length:10},(_,i)=>({id:120+i,title:'An issue',labels:['G1','review']}))}}};
vm.runInContext(`jumpRepos=[{repo:'origin/team/api'},{repo:'hidden/team/api'}]`,box);
const options=q=>JSON.parse(JSON.stringify(box.jumpSuggestions(q,view,'issues')));
test('jump ranks prefixes, words and substrings, kind ties then natural titles',()=>{
 assert.deepEqual(options('G').slice(0,4).map(o=>[o.kind,o.label]),[['milestone','G1'],['milestone','G2'],['milestone','G11'],['label','G1']]);
 assert.ok(options('working').some(o=>o.kind==='view'));assert.equal(options('ork').filter(o=>o.kind==='view').length,1);assert.equal(options('or').filter(o=>o.kind==='view').length,0);
 assert.equal(options('api').filter(o=>o.kind==='repo').length,1);
});
test('numeric jump always opens the exact issue even outside the current page',()=>{
 for(const q of ['#12','999999']){const o=options(q);assert.ok(o.length<=8);assert.equal(o.at(-1).kind,'search');assert.equal(o.find(o=>o.kind==='issue').href,'/issues/'+q.replace('#','')+box.location.search);}
 assert.equal(options('').length,0);
});
test('jump links retain explicit view and scope and clear cursors',()=>{
 for(const o of options('G')){const q=new URL(o.href,'http://test').searchParams;assert.equal(q.get('view'),'all');assert.equal(q.has('before'),false);assert.equal(q.get('repo'),'origin/team/api');}
 const last=options('<img onerror=alert(1)>').at(-1);assert.equal(new URL(last.href,'http://test').searchParams.get('query'),'<img onerror=alert(1)>');
});

test('short word prefixes use whitespace, slash and hyphen boundaries only',()=>{
 view.jumpData.page.milestones.push({id:4,title:'Before/After-start'});
 for(const q of ['af','st'])assert.ok(options(q).some(o=>o.label==='Before/After-start'&&o.score===1));
 for(const q of ['w','wo'])assert.ok(options(q).some(o=>o.label==='Working'&&o.score===0));
 assert.equal(options('tu').filter(o=>o.kind==='view').length,0); // the s in Stuck is not a word boundary
 assert.equal(options('e').filter(o=>o.label==='Closed').length,0); // the s in Closed is not a boundary
});

test('search switches to All and remembers the prior view across edits',()=>{
 view.jumpData.choice.view='working';
 for(const prior of [null,'waiting']) {
  view.jumpData.choice.query=prior?'old':null;view.jumpData.choice.returnView=prior;
  const q=new URL(options('flaky').at(-1).href,'http://test').searchParams;
  assert.equal(q.get('view'),'all');assert.equal(q.get('returnView'),prior||'working');
  assert.equal(q.has('state'),false);assert.equal(q.has('before'),false);assert.equal(q.get('repo'),'origin/team/api');
 }
 view.jumpData.choice.view='all';
});


test('exact numeric jump survives crowded milestones and labels',()=>{
 const crowded={jumpData:{choice:view.jumpData.choice,page:{milestones:Array.from({length:9},(_,i)=>({id:1000+i,title:'12 phase '+i})),issues:[{id:999,labels:['12 ready']}]}}};
 for(const q of ['#12','12']){
  const found=JSON.parse(JSON.stringify(box.jumpSuggestions(q,crowded,'issues')));
  assert.equal(found[0].kind,'issue','exact numeric jump must precede competing suggestions');
  assert.equal(found[0].href,'/issues/12'+box.location.search);
  assert.equal(found.length,8);assert.equal(found.at(-1).kind,'search');
 }
 for(const page of ['runs','repos','status'])assert.equal(box.jumpSuggestions('12',crowded,page)[0].href,'/issues/12');
});

test('jump milestone resets an active view and keeps filters',()=>{
 view.jumpData.choice.view='working';
 const q=new URL(options('G1').find(o=>o.kind==='milestone').href,'http://test').searchParams;
 assert.equal(q.get('view'),'all');assert.equal(q.get('milestone'),'3');assert.equal(q.has('before'),false);assert.equal(q.get('label'),'ready');
 view.jumpData.choice.view='all';
});


test('numeric issue jump offers the same exact destination on every page, including detail pages',()=>{
 for(const query of [' #2232 ',' 2232 '])for(const page of ['issues','runs','repos','status',undefined]) {
  const found=JSON.parse(JSON.stringify(box.jumpSuggestions(query,view,page)));
  assert.deepEqual(found[0],{label:'issue #2232',kind:'issue',href:'/issues/2232'+(page==='issues'?box.location.search:''),score:0,order:-1},'numeric issue jump on '+page);
 }
 for(const query of ['#','#abc','#12x','##12'])for(const page of ['runs','repos','status'])assert.equal(box.jumpSuggestions(query,view,page).some(o=>o.kind==='issue'),false);
});

test('nonnumeric branch and run suggestions keep their scope and destinations',()=>{
 const runs={jumpData:{choice:{},runs:[{id:'abcdef123456',repo:'origin/team/api',ref:'refs/heads/feature/ready'}]}};
 box.refName=ref=>ref.replace('refs/heads/','');
 for(const query of ['feature/ready','refs/heads/feature/ready']) {
  const found=box.jumpSuggestions(query,runs,'runs');
  assert.ok(found.some(o=>o.kind==='branch'&&o.href==='/runs?ref=refs%2Fheads%2Ffeature%2Fready&view=all'));
  assert.equal(found.some(o=>o.kind==='issue'),false);
 }
 assert.equal(box.jumpSuggestions('abcdef123456',runs,'runs')[0].href,'/runs/abcdef123456');
 for(const page of ['issues','repos','status'])assert.equal(box.jumpSuggestions('abcdef123456',runs,page).some(o=>o.kind==='run'||o.kind==='branch'),false);
});

test('repository jump keeps canonical issue filters and opens Runs elsewhere',()=>{
 for(const page of ['issues','runs','repos','status']) {
  const found=box.jumpSuggestions('api',view,page).find(o=>o.kind==='repo');
  const url=new URL(found.href,'http://test');
  assert.equal(url.pathname,page==='issues'?'/issues':'/runs');
  assert.equal(url.searchParams.get(page==='issues'?'repo':'repos'),'origin/team/api');
  if(page==='issues') {
   assert.equal(url.searchParams.get('view'),'all');assert.equal(url.searchParams.get('milestone'),'5');assert.equal(url.searchParams.get('label'),'ready');
   assert.equal(url.searchParams.has('before'),false);assert.equal(url.searchParams.has('repos'),false);
  } else assert.deepEqual([...url.searchParams.keys()],['repos']);
 }
});

test('detail milestone discovery is lazy, shared across typing and bounded by the view lifetime',async()=>{
 const source=await readFile(new URL('../../internal/api/ui/jump.js',import.meta.url),'utf8');
 for(const [pathname,pageName,expected] of [['/issues/42','issues',1],['/issues','issues',0],['/runs','runs',0]])for(const abort of [false,true])for(const fails of [false,true]) {
  const node=(tag,attrs={},...children)=>({tag,attrs,value:attrs.value||'',children:children.flat(),setAttribute(){},removeAttribute(){},replaceChildren(...nodes){this.children=nodes;}});
  const region=node('div'),controller=new AbortController(),v={controller};let reads=0,finish;
  const ctx={URLSearchParams,location:{search:'',pathname},h:node,ResizeObserver:class {observe(){} disconnect(){}},document:{querySelector:s=>s==='#header-jump input'?null:region,fonts:{ready:Promise.resolve()}},readIssuePage:(q,signal,workspace)=>{reads++;assert.equal(q.limit,1);assert.equal(signal,controller.signal);assert.equal(workspace,true);return new Promise((resolve,reject)=>{finish=()=>fails?reject(Error('unavailable')):resolve({milestones:[{id:7,title:'Plan'}]});});}};
  vm.createContext(ctx);vm.runInContext(source,ctx);ctx.jumpSuggestions=()=>[];
  ctx.mountHeaderJump(v,pageName);const input=region.children[0];ctx.document.activeElement=input;
  input.attrs.onfocus();assert.equal(reads,0,'focus keeps detail at one initial issue read');
  input.attrs.oninput();assert.equal(reads,0,'empty input needs no discovery');
  input.value='Plan';input.attrs.oninput();input.attrs.oninput();assert.equal(reads,expected,'typing shares one metadata read');
  if(abort)controller.abort();if(finish)finish();await new Promise(setImmediate);
  assert.equal(!!v.jumpMilestones,!!expected&&!abort&&!fails,'aborted or failed reads keep the existing suggestions');
 }
 const discovered={...view,jumpMilestones:[{id:7,title:'Upgrade without downtime'}]};
 assert.ok(box.jumpSuggestions('Upgrade',discovered,'issues').some(n=>n.label==='Upgrade without downtime'));
});

test('numeric jumps carry issue filters only when leaving an issue view',()=>{
 const previous=box.location.search;
 try {
  for(const page of ['runs','repos','status',undefined]){
   box.location.search='?view=running&repos=origin%2Fteam%2Fapi&ref=main&before=9';
   assert.equal(box.jumpSuggestions('42',view,page).find(o=>o.kind==='issue').href,'/issues/42');
  }
  box.location.search='?view=working&milestone=7&label=ready';
  assert.equal(box.jumpSuggestions('42',view,'issues').find(o=>o.kind==='issue').href,'/issues/42'+box.location.search);
 } finally {box.location.search=previous;}
});

test('milestone jump shows the short title and matches either name',()=>{
 const page={milestones:[{id:7,title:'Quarterly delivery of signed builds',short_title:'Signed builds Q4'}],issues:[]};
 for(const q of ['Q4','quarterly']) {
  const found=JSON.parse(JSON.stringify(box.jumpSuggestions(q,{jumpData:{choice:{view:'all'},page}},'issues'))).filter(o=>o.kind==='milestone');
  assert.deepEqual(found.map(o=>o.label),['Signed builds Q4']);
 }
});
