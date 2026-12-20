import {runLaneQueue} from './lane-queue.mjs';
import {AsyncLocalStorage} from 'node:async_hooks';
import {assertBrowserEvents} from './cdp.mjs';
import {assertWorkspaceReads} from './one-line-rows.mjs';
import {browserLanes,browserLanePlan,assertBrowserPartition,browserLaneSelection,assertBrowserLaneCoverage} from './suite-lanes.mjs';
import {readFile,writeFile,mkdtemp,rm,readdir,mkdir,chmod,lstat} from 'node:fs/promises';
import {writableCopy} from './writable-copy-unit.mjs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {execFileSync,spawnSync} from 'node:child_process';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const source=await readFile(new URL('./check.mjs',import.meta.url),'utf8');
const selections={
 'design-web':['designWeb'],
 'design-pass':['designPass'],
 captures:['captures'],
 'issue-holder':['issueHolder'],
 'vendor-glyphs':['vendorGlyphs'],
 'assisted-steps':['assistedSteps'],
 'event-reads':['eventReads'],
 'held-log':['heldLog'],
 'hold-release':['holdRelease'],
 'hold-stats':['holdStats'],
 'initial-timeout':['initialTimeout'],
 'issue-followup':['issueFollowup'],
 'issue-tabs':['issueTabs'],
 'issues-followup':['issuesFollowup'],
 'list-rows':['listRows'],
 'live-events':['liveEvents'],
 'liveness':['liveness'],
 'log-handoff':['logHandoff'],
 'log-pane':['logPane'],
 'milestone-segments':['milestoneSegments'],
 'notice-hold':['noticeHold'],
 pages:['pagesDesign'],
 'panel-state':['panelState'],
 'parallel':['parallel'],
 'progress':['progress'],
 'relative-times':['relativeTimes'],
 'rule-checks':['ruleChecks'],
 'run-design-a':['runDesignA'],
 'run-header':['runHeader'],
 'run-messages':['runMessages'],
 'run-reasons':['runReasons'],
 'run-review':['runReview'],
 'run-views':['runViews'],
 'narrow-viewport':['narrowViewport'],
 'stable-header':['stableHeader'],
 'busy-thread-pool':['busyThreadPool'],
 'starting-run':['startingRun','startingRun'],
 'ui-nits':['uiNits','holdStats'],
 'upgrade':['upgrade'],
 'upstreams':['upstreams'],
 'waiting-log':['waitingLog'],
 'waiting-pace':['waitingPace'],
};
const full=[
 'designWeb',
 'ruleChecks',
 'vendorGlyphs',
 'runReview',
 'pagesDesign',
 'runReasons',
 'runDesignA',
 'narrowViewport',
 'noticeHold',
 'issueHolder',
 'issueTabs',
 'relativeTimes',
 'issueFollowup',
 'milestoneSegments',
 'uiNits',
 'runMessages',
 'runViews',
 'issuesFollowup',
 'holdStats',
 'holdRelease',
 'listRows',
 'heldLog',
 'logPane',
 'logHandoff',
 'assistedSteps',
 'designPass',
 'stableHeader',
 'busyThreadPool',
 'upgrade',
 'eventReads',
 'liveEvents',
 'startingRun',
 'startingRun',
 'progress',
 'panelState',
 'waitingLog',
 'waitingPace',
 'initialTimeout',
 'liveness',
 'behavior',
 'selectedWorkflow',
 'statusSettings',
 'runHeader',
 'parallel',
 'captures',
 'upstreams',
 'busy',
];
const behavior=full.filter(name=>!['statusSettings','runHeader','parallel','captures','repositories','busy'].includes(name));
const withoutClient=new Set(['noticeHold','holdRelease','heldLog','progress','panelState','waitingLog','waitingPace','initialTimeout','busy']);

async function run(args=[],text=source,{fail,beforeTask,workers=2,failLaunch,failWrite,files=new Map()}={}) {
 const calls=[],events=[],errors=[],writes=[],logs=[],owned=new Set(),active=new Set(),scopes=new AsyncLocalStorage();let maximum=0;
 const box={process:{argv:['node','check.mjs',...args],env:{OBERTH_UI_ARTIFACTS:'/artifacts'}},console:{log:line=>logs.push(line),error:message=>errors.push(message)}};
 const launch=async options=>{
  if(options.artifacts==='/artifacts/'+failLaunch)throw Error('injected launch failure');
  assert.ok(scopes.getStore(),'client launch belongs to its lane scope');
  let closed=false;
  const browser={artifacts:options.artifacts,requests:[],events:[],origin:'http://lane.example',loaded:async(...args)=>events.push(['loaded',...args]),
   checkFatal:()=>events.push(['isolated-fatal',options.artifacts]),close:async()=>{if(!closed){closed=true;events.push(['isolated-close',options.artifacts]);}}};
  owned.add(browser);scopes.getStore()?.push(browser);events.push(['isolated-launch',options.artifacts]);return browser;
 };
 const imports=[...text.matchAll(/^import \{([^}]+)\} from .+;$/gm)];
 for(const match of imports)for(const name of match[1].split(','))box[name]=async(...args)=>{
  assert.deepEqual(args,withoutClient.has(name)?[]:name==='startingRun'?[args[0],calls.filter(c=>c==='startingRun').length?'':'prepare']:[args[0]]);
  if(!withoutClient.has(name))assert.ok(owned.has(args[0]),name+' owns its client');
  const browser=withoutClient.has(name)?await launch({artifacts:'/artifacts/'+name}):args[0];
  calls.push(name);await beforeTask?.(name,browser,errors);if(name===fail||Array.isArray(fail)&&fail.includes(name))throw new Error('injected failure');return name;
 };
 Object.assign(box,{browserLanes,browserLaneSelection,assertBrowserLaneCoverage,assertWorkspaceReads,launch,runLaneQueue,browserWorkers:()=>workers,mkdir:async()=>{},rm:async path=>{files.delete(path);},step:()=>{},assertBrowserEvents,
  withStepScope:async(name,task,clients)=>scopes.run(clients,async()=>{active.add(name);maximum=Math.max(maximum,active.size);try{return await task();}finally{active.delete(name);}}),
  check:(ok,message)=>assert.ok(ok,message),writeFile:async(path,data)=>{if(path==='/artifacts/'+failWrite)throw Error('injected '+failWrite+' write failure');const value=JSON.parse(data);files.set(path,value);writes.push([path,value]);}});
 await vm.runInNewContext('(async()=>{'+text.replace(/^import .+;$/gm,'')+'})()',box);
 return {calls,events,errors,writes,logs,maximum,exitCode:box.process.exitCode,owned};
}
const success=result=>result.writes.find(([path])=>path==='/artifacts/checks.json');
function closedOnce(result){for(const browser of result.owned)assert.equal(result.events.filter(e=>e[0]==='isolated-close'&&e[1]===browser.artifacts).length,1,browser.artifacts);}

test('full, behavior-only and empty selection retain all checks and artifacts',async()=>{
 for(const [args,expected] of [[[],full],[['--behavior-only'],behavior],[['--only='],full]]){
  const result=await run(args);assert.deepEqual(result.errors,[]);
  assert.deepEqual([...result.calls].sort(),[...expected].sort(),'no check lost or duplicated');
  assert.ok(result.maximum<=2);closedOnce(result);
  assert.deepEqual(Object.values(success(result)[1]).flat(),expected,'stable result schema/order');
  assert.equal(result.logs.length,expected.length,'one line per call');
 }
});
// Frozen v0.30.49 scheduling contract, independent of the queue implementation.
const releasedAuxiliary=new Set(['narrowViewport','noticeHold','issueTabs','holdRelease','heldLog','logPane','progress','panelState','waitingLog','waitingPace','initialTimeout']);
test('quota shards retain the released shared main client and auxiliary order',async()=>{
 for(const part of [0,1]) {
  const seen=new Map(),finished=new Set();
  const result=await run(['--shard='+part],source,{workers:1,beforeTask:async(name,browser)=>{
   if(name==='listRows')for(const prior of ['narrowViewport','noticeHold','issueTabs','holdRelease'])if(seen.has(prior))assert.ok(finished.has(prior),'released auxiliary checkpoint: '+prior);
   const clients=seen.get(name)||[];clients.push(browser);seen.set(name,clients);finished.add(name);
  }});
  assert.equal(result.exitCode,undefined);closedOnce(result);assert.ok(result.maximum<=2);
  const expected=full.filter(name=>browserLanePlan()[part].includes(name));
  const main=expected.filter(name=>!releasedAuxiliary.has(name)&&name!=='busy'),aux=expected.filter(name=>releasedAuxiliary.has(name));
  assert.deepEqual(result.calls.filter(name=>main.includes(name)),main,'released main order');
  assert.deepEqual(result.calls.filter(name=>releasedAuxiliary.has(name)),aux,'released auxiliary order');
  const client=seen.get(main[0])[0];for(const name of main)assert.ok(seen.get(name).every(value=>value===client),'released shared main client: '+name);
  for(const name of aux)assert.ok(seen.get(name).every(value=>value!==client),'auxiliary client isolation: '+name);
 }
});
test('quota shards overlap the released main and auxiliary chains',{timeout:30000},async()=>{
 const partition=browserLanePlan(),part=partition.findIndex(names=>names.includes('issueTabs'));
 const main=full.find(name=>partition[part].includes(name)&&!releasedAuxiliary.has(name)&&full.indexOf(name)>full.indexOf('issueTabs'));
 let tabs,entered,release;
 const both=[new Promise(resolve=>{tabs=resolve;}),new Promise(resolve=>{entered=resolve;})],blocked=new Promise(resolve=>{release=resolve;});
 const pending=run(['--shard='+part],source,{workers:1,beforeTask:async name=>{
  if(name==='issueTabs'){tabs();await blocked;}
  if(name===main){entered();await blocked;}
 }});
 await Promise.all(both);release();const result=await pending;assert.equal(result.exitCode,undefined);closedOnce(result);
});
test('quota shards wait for auxiliary lanes at the checkpoint and run busy alone',async()=>{
 for(const part of [0,1]) {
  const active=new Set(),late='listRows';let alone=false;
  const result=await run(['--shard='+part],source,{workers:1,beforeTask:async name=>{
   if(name===late)assert.deepEqual([...active],[],'released auxiliary checkpoint');
   if(name==='busy'){alone=true;assert.deepEqual([...active],[],'busy runs alone');}
   active.add(name);if(releasedAuxiliary.has(name))await new Promise(resolve=>setTimeout(resolve,5));active.delete(name);
  }});
  assert.deepEqual(result.errors,[]);assert.equal(alone,browserLanePlan()[part].includes('busy'));
  if(alone){
   const at=(kind,artifacts)=>result.events.findIndex(event=>event[0]===kind&&event[1]===artifacts);
   assert.ok(at('isolated-close','/artifacts/main-0')<at('isolated-launch','/artifacts/busy'),'busy starts after the main client closes');
  }
 }
});
test('a failed main lane gives the next lane a fresh client',async()=>{
 const partition=browserLanePlan(),part=partition.findIndex(names=>names.includes('designWeb'));
 const seen=new Map(),result=await run(['--shard='+part],source,{workers:1,fail:'designWeb',beforeTask:async(name,browser)=>{seen.set(name,browser.artifacts);}});
 assert.equal(result.exitCode,1);closedOnce(result);
 assert.equal(seen.get('designWeb'),'/artifacts/main-0');
 const next=full.slice(full.indexOf('designWeb')+1).find(name=>partition[part].includes(name)&&!releasedAuxiliary.has(name)&&name!=='busy');
 assert.equal(seen.get(next),'/artifacts/main-1');
});
test('a failed main launch is reported once and later lanes still run',async()=>{
 const result=await run(['--shard=1'],source,{workers:1,failLaunch:'main-0'});
 assert.equal(result.exitCode,1);closedOnce(result);
 const expected=full.filter(name=>browserLanePlan()[1].includes(name));
 assert.equal(result.calls.length,expected.length-1);assert.equal(result.logs.filter(line=>line.startsWith('UI lane ')).length,expected.length);
 assert.equal(result.errors.filter(message=>message.includes('injected launch failure')).length,1);
});
test('only quota shards use the released scheduling',async()=>{
 for(const [args,options,released] of [[['--shard=1'],{workers:1},true],[['--shard=1'],{workers:2},false],[[],{workers:1},false],[['--only=design-web'],{workers:1},false]]) {
  const result=await run(args,source,options);assert.deepEqual(result.errors,[]);closedOnce(result);
  assert.equal(result.events.some(event=>event[1]==='/artifacts/main-0'),released,JSON.stringify([args,options]));
 }
});
test('released scheduling keeps later lanes and the final audit after a main failure',async()=>{
 const part=browserLanePlan().findIndex(names=>names.includes('designWeb'));
 const result=await run(['--shard='+part],source,{workers:1,fail:'designWeb',beforeTask:async(name,browser)=>{
  if(name==='designWeb'){const close=browser.close;browser.close=async()=>{await close();browser.requests.push({path:'/mcp',body:'issue_update'});};}
 }});
 assert.equal(result.exitCode,1);assert.equal(success(result),undefined);closedOnce(result);
 assert.deepEqual([...result.calls].sort(),full.filter(name=>browserLanePlan()[part].includes(name)).sort());
 assert.ok(result.errors.some(message=>message.includes('designWeb: injected failure')));
 assert.equal(result.errors.filter(message=>message.includes('workspaceAudit: workspace made a mutation')).length,1);
});
test('whole lanes overlap within two workers and busy runs after all other lanes',{timeout:30000},async()=>{
 let release,entered;const blocked=new Promise(resolve=>{release=resolve;}),started=new Promise(resolve=>{entered=resolve;});let other=false;
 const result=await run([],source,{beforeTask:async name=>{
  if(name==='listRows'){entered();await blocked;}
  if(name==='ruleChecks'){await started;other=true;release();}
  if(name==='busy')assert.ok(other);
 }});
 assert.deepEqual(result.errors,[]);assert.equal(result.maximum,2);assert.equal(result.calls.at(-1),'busy');
 const serial=await run([],source,{workers:1});assert.equal(serial.maximum,1);assert.deepEqual(serial.errors,[]);
});
test('main and auxiliary failures refuse success artifacts and close every owned client',async()=>{
 for(const fail of ['narrowViewport','issueTabs','logPane','heldLog','designWeb']){
  const result=await run([],source,{fail});
  assert.equal(result.exitCode,1,fail);assert.equal(success(result),undefined,fail);
  assert.ok(result.errors.some(message=>message.includes(fail+': injected failure')),fail);
  assert.deepEqual([...result.calls].sort(),[...full].sort(),'every lane runs after a failure');closedOnce(result);
 }
});
test('launch failures report every attempted invocation and leave later lanes running',async()=>{
 for(const failLaunch of ['designWeb','startingRun']){
  const result=await run([],source,{failLaunch});
  assert.equal(result.exitCode,1);assert.equal(success(result),undefined);closedOnce(result);
  assert.equal(result.errors.length,1);assert.match(result.errors[0],new RegExp(failLaunch+': injected launch failure'));
  assert.deepEqual([...result.calls].sort(),full.filter(name=>name!==failLaunch).sort());
  assert.equal(result.logs.length,full.length,'one timing line for each attempted invocation');
  assert.equal(result.calls.at(-1),'busy');
 }
});

test('all failed lanes are printed once even when the main lane fails',async()=>{
 for(const fail of [['narrowViewport','designWeb'],['heldLog','waitingPace']]){
  const result=await run([],source,{fail});
  assert.equal(result.exitCode,1,'a failing lane must keep the exit nonzero');assert.equal(success(result),undefined);assert.equal(result.errors.length,fail.length);
  assert.deepEqual([...result.calls].sort(),[...full].sort());
  for(const name of fail)assert.equal(result.errors.filter(message=>message.includes(name+': injected failure')).length,1,name);
 }
});
test('a lane failure is written before later lanes finish',async()=>{
 let seen;const result=await run([],source,{fail:'designWeb',beforeTask:async(name,browser,errors)=>{if(name==='busy')seen=[...errors];}});
 assert.equal(result.exitCode,1);assert.equal(seen.length,1,'a later hang must not hide an earlier failure');assert.match(seen[0],/designWeb: injected failure/);
});
test('a green run removes the previous failure artifact in the same directory',async()=>{
 const files=new Map();
 const failed=await run(['--only=rule-checks'],source,{fail:'ruleChecks',files});
 assert.equal(failed.exitCode,1);assert.equal(files.get('/artifacts/failures.json')[0].name,'ruleChecks');
 const green=await run(['--only=rule-checks'],source,{files});
 assert.equal(green.exitCode,undefined);assert.ok(success(green));
 assert.equal(files.has('/artifacts/failures.json'),false,'a green run must not retain old failures');
});
test('artifact write failures preserve the complete lane failure list',async()=>{
 const result=await run([],source,{fail:['designWeb','narrowViewport'],failWrite:'failures.json'});
 assert.equal(result.exitCode,1);assert.equal(success(result),undefined);closedOnce(result);
 assert.deepEqual([...result.calls].sort(),[...full].sort());
 assert.equal(result.errors.length,3);
 for(const name of ['designWeb','narrowViewport'])assert.equal(result.errors.filter(line=>line.includes(name+': injected failure')).length,1);
 assert.ok(result.errors.some(line=>line.includes('artifacts: injected failures.json write failure')));
 const timing=await run([],source,{failWrite:'lane-timings.json'});
 assert.equal(timing.exitCode,1);assert.equal(success(timing),undefined);
 assert.ok(timing.errors.some(line=>line.includes('injected lane-timings.json write failure')));
});

test('isolated lanes retain the existing cumulative read-only audit',async()=>{
 for(const lane of ['issueTabs','heldLog','busy']){
  const result=await run([],source,{beforeTask:async(name,browser)=>{
   if(name===lane){const close=browser.close;browser.close=async()=>{await close();browser.requests.push({path:'/mcp',body:'{"params":{"name":"issue_update"}}'});};}
  }});
  assert.equal(result.exitCode,1,'late mutations from '+lane+' reach the audit');
  assert.ok(result.errors.some(message=>message.includes('workspaceAudit: workspace made a mutation')));assert.equal(success(result),undefined);
 }
});
test('isolated browsers retain runtime-error and own-origin audits through shutdown',async()=>{
 for(const [event,message] of [
  [{method:'Runtime.exceptionThrown',params:{exceptionDetails:{text:'late failure'}}},'script exceptions'],
  [{method:'Network.requestWillBeSent',params:{request:{url:'https://outside.invalid/request'}}},'external page request'],
 ]){
  const result=await run([],source,{beforeTask:async(name,browser)=>{
   if(name!=='narrowViewport')return;const close=browser.close;browser.close=async()=>{await close();browser.events.push(event);};
  }});
  assert.equal(result.exitCode,1);assert.ok(result.errors.some(text=>text.includes('narrowViewport: '+message)));assert.equal(success(result),undefined);closedOnce(result);
 }
});
test('every existing --only name keeps its checks, including compound selections',async()=>{
 for(const [name,expected] of Object.entries(selections))for(const flags of [[],['--behavior-only']]){
  const result=await run(['--only='+name,...flags]);
  assert.deepEqual(result.errors,[],name);assert.deepEqual(result.calls,expected,name);
  assert.deepEqual(Object.values(success(result)[1]).flat(),expected,name);closedOnce(result);assert.equal(result.maximum,1);
 }
 assert.deepEqual((await run(['--only=design-web','--only=invalid'])).calls,['designWeb']);
});
test('unknown browser checks are refused without dispatch or artifacts',async()=>{
 for(const name of ['invalid','behavior','busy','Pages']){
  const result=await run(['--only='+name]);
  assert.equal(result.exitCode,1);assert.deepEqual(result.calls,[]);assert.deepEqual(result.writes,[]);
  assert.match(result.errors[0],new RegExp('unknown browser check '+name));assert.deepEqual(result.events,[]);
 }
});
test('browser check module inventory',async()=>{
 const root=new URL('.',import.meta.url),reached=new Set();
 const pending=['check.mjs','workspace-fixture-unit.mjs'].map(name=>new URL(name,root));
 while(pending.length){
  const file=pending.pop();if(reached.has(file.href))continue;reached.add(file.href);
  const text=await readFile(file,'utf8');
  for(const match of text.matchAll(/^import .+ from ['"]([^'"]+)['"];$/gm)){
   if(match[1].startsWith('.'))pending.push(new URL(match[1],file));
  }
 }
 const missing=(await readdir(root,{recursive:true})).filter(name=>name.endsWith('.mjs')&&!/-(unit|controls)\.mjs$/.test(name)&&!reached.has(new URL(name,root).href)).sort();
 assert.deepEqual(missing,[],'unregistered browser check modules: '+missing.join(', '));
 const dispatched=new Set((await Promise.all([run(),...Object.keys(selections).map(name=>run(['--only='+name]))])).flatMap(result=>result.calls));
 for(const match of source.matchAll(/^import \{([^}]+)\} from '(\.\/[^']+)';$/gm)){
  if(['./cdp.mjs','./suite-lanes.mjs','./lane-queue.mjs','./browser-workers.mjs'].includes(match[2]))continue;
  for(const name of match[1].split(',').map(name=>name.trim()))if(name!=='assertWorkspaceReads')assert.ok(dispatched.has(name),'undispatched browser check: '+name);
 }
});
test('browser removal controls target lanes in the shard inventory',async()=>{
 const root=new URL('.',import.meta.url);
 const fullLanes=new Set(browserLanePlan().flat());
 for (const file of (await readdir(root)).filter(name=>name.endsWith('-controls.mjs'))) {
  const text=await readFile(new URL(file,root),'utf8');
  for (const [,lane] of text.matchAll(/(?:["']?only["']?\s*:\s*|inLane\(\s*)["']([a-z-]+)["']/g)) {
   assert.ok(selections[lane]?.every(name=>fullLanes.has(name)),file+' targets an unsharded browser check: '+lane);
  }
 }
});
test('inventory guard refuses unregistered and imported but undispatched modules',async()=>{
 const directory=await mkdtemp(join(tmpdir(),'browser-check-inventory-'));
 try {
  await writableCopy(new URL('.',import.meta.url),directory);
  await writeFile(join(directory,'unregistered-check.mjs'),'export async function unregisteredCheck(client) { return client; }\n');
  const env={...process.env};delete env.NODE_TEST_CONTEXT;
  for(const imported of [false,true]){
   await writeFile(join(directory,'check.mjs'),(imported?"import {unregisteredCheck} from './unregistered-check.mjs';\n":'')+source);
   const result=spawnSync(process.execPath,['--test','--test-name-pattern=^browser check module inventory$',join(directory,'check-unit.mjs')],{env,encoding:'utf8'});
   assert.equal(result.status,1,result.stdout+result.stderr);
   assert.match(result.stdout+result.stderr,imported?/undispatched browser check: unregisteredCheck/:/unregistered browser check modules: unregistered-check.mjs/);
  }
 } finally {await rm(directory,{recursive:true});}
});
function assertAllowlist(text,names=Object.keys(selections)) {
 const list=text.match(/if\(only\)check\(\[([\s\S]*?)\]\.includes\(only\)/)[1];
 assert.deepEqual(list.trim().split('\n').map(line=>line.trim()),[...names].sort().map(name=>"'"+name+"',"),'allowlist must be sorted with one name per line');
}
test('allowlist stays sorted with one name per line',()=>assertAllowlist(source));
test('two branches adding different checks merge cleanly and both names dispatch',async()=>{
 const directory=await mkdtemp(join(tmpdir(),'browser-check-merge-'));
 const env={...process.env,GIT_AUTHOR_NAME:'Browser Check Fixture',GIT_AUTHOR_EMAIL:'fixture@example.invalid',
  GIT_COMMITTER_NAME:'Browser Check Fixture',GIT_COMMITTER_EMAIL:'fixture@example.invalid'};
 const git=(...args)=>execFileSync('git',['-C',directory,...args],{env,encoding:'utf8'}).trim();
 try {
  git('init','-q');
  await writeFile(join(directory,'check.mjs'),source);
  git('add','.');git('commit','-qm','Base browser checks');const base=git('rev-parse','HEAD');
  const branches=[];
  for(const [anchor,name,fn,importLine] of [
   ['design-pass','containers-extra','containersExtra',"import {eventReads} from './event-reads.mjs';"],
   ['waiting-log','waiting-extra','waitingExtra',"import {waitingLog} from './waiting-log.mjs';"],
  ]){
   git('checkout','-q','--detach',base);
   const allow=source.match(new RegExp("[ \\t]*'"+anchor+"',"))[0];
   const dispatch=source.split('\n').find(line=>line.startsWith(" if(!only||only==='"+anchor+"')"));
   assert.ok(dispatch);
   const added=source.replace(allow,allow.replace("'"+anchor+"',","'"+name+"',")+'\n'+allow)
    .replace(importLine,"import {"+fn+"} from './"+name+".mjs';\n"+importLine)
    .replace(dispatch," if(!only||only==='"+name+"')result."+fn+'=await checked("'+fn+'", client => '+fn+'(client));\n'+dispatch);
   await writeFile(join(directory,'check.mjs'),added);
   await writeFile(join(directory,name+'.mjs'),'export async function '+fn+'(client) { return client; }\n');
   git('add','.');git('commit','-qm','Add '+name);branches.push(git('rev-parse','HEAD'));
  }
  const tree=git('merge-tree','--write-tree',...branches).split('\n')[0];
  const merged=git('show',tree+':check.mjs');
  assertAllowlist(merged,[...Object.keys(selections),'containers-extra','waiting-extra']);
  for(const [name,fn] of [['containers-extra','containersExtra'],['waiting-extra','waitingExtra']]){
   assert.match(git('show',tree+':'+name+'.mjs'),new RegExp('export async function '+fn));
   const result=await run(['--only='+name],merged);assert.deepEqual(result.errors,[]);assert.deepEqual(result.calls,[fn]);
  }
 } finally {await rm(directory,{recursive:true});}
});

test('fixture copies are writable without changing a read-only source',async()=>{
 const root=await mkdtemp(join(tmpdir(),'writable-copy-')),input=join(root,'input'),destination=join(root,'copy');
 await mkdir(input);await writeFile(join(input,'file'),'original');await chmod(join(input,'file'),0o400);await chmod(input,0o500);
 try {
  await writableCopy(input,destination);
  assert.equal((await lstat(join(destination,'file'))).mode&0o777,0o600);
  await writeFile(join(destination,'file'),'changed');
  assert.equal((await lstat(join(input,'file'))).mode&0o777,0o400);
  assert.equal(await readFile(join(input,'file'),'utf8'),'original');
 } finally {await chmod(input,0o700);await chmod(destination,0o700).catch(error=>{if(error.code!=='ENOENT')throw error;});await rm(root,{recursive:true});}
});

test('weighted UI halves execute the complete browser corpus exactly once',async()=>{
 const halves=browserLanePlan(),calls=[];
 const estimates=halves.map(names=>browserLanes.filter(lane=>names.includes(lane.name)).reduce((sum,lane)=>sum+lane.seconds*lane.calls,0));
 assert.ok(Math.max(...estimates)<600,'node-weighted UI halves must fit their unchanged budget: '+estimates);
 assert.notEqual(halves.findIndex(names=>names.includes('listRows')),halves.findIndex(names=>names.includes('issueTabs')),'the two longest UI lanes must be separated');
 for(const name of ['listRows','runMessages','runViews'])assert.ok(halves[0].includes(name),name+' stays in its original shard');
 for(const name of ['captures','issueFollowup','pagesDesign','upstreams'])assert.ok(halves[1].includes(name),name+' stays in its original shard');
 for(let index=0;index<2;index++) {
  const result=await run(['--shard='+index]);assert.deepEqual(result.errors,[]);
  assert.deepEqual([...result.calls].sort(),full.filter(name=>halves[index].includes(name)).sort());
  assert.deepEqual(Object.values(success(result)[1]).flat().sort(),[...result.calls].sort());
  calls.push(...result.calls);
 }
 assert.deepEqual(calls.sort(),[...full].sort(),'UI halves must neither omit nor duplicate any invocation');
 assert.ok(halves.every(half=>half.length>0));
});
test('UI partition rejects missing, duplicate and unregistered lanes, including later additions',async()=>{
 const halves=browserLanePlan();
 assert.throws(()=>assertBrowserPartition([halves[0].slice(1),halves[1]]),/cover every registered lane/);
 assert.throws(()=>assertBrowserPartition([halves[0],[...halves[1],halves[0][0]]]),/both halves/);
 assert.throws(()=>assertBrowserPartition(halves,[...browserLanes,{name:'futureLane',seconds:1,calls:1}]),/cover every registered lane/);
 const extra=source.replace(" const result={};"," const result={}; await checked('futureLane',()=>Promise.resolve());");
 const omitted=source.replace("result.designWeb=await checked('designWeb',client=>designWeb(client));","result.designWeb=undefined;");
 for(const [text,message] of [[extra,'unregistered browser lane futureLane'],[omitted,'complete inventory']]) {
  const results=await Promise.all([run(['--shard=0'],text),run(['--shard=1'],text)]);
  assert.ok(results.some(result=>result.exitCode===1&&result.errors.some(error=>error.includes(message))));
  assert.ok(results.filter(result=>result.exitCode===1).every(result=>!success(result)));
 }
 for(const args of [['--shard=2'],['--shard=0','--only=design-web'],['--shard=0','--behavior-only'],['--shard=0','--shard=1']]) {
  const result=await run(args);assert.equal(result.exitCode,1);assert.deepEqual(result.calls,[]);assert.deepEqual(result.writes,[]);
 }
});
test('each UI half preserves the cumulative read-only request audit',async()=>{
 const index=browserLanePlan().findIndex(names=>!names.includes('oneLineRows'));let injected=false;
 const result=await run(['--shard='+index],source,{beforeTask:async(name,browser)=>{
  if(!injected&&browser?.requests){browser.requests.push({path:'/mcp',body:'{"params":{"name":"issue_update"}}'});injected=true;}
 }});
 assert.ok(injected);assert.equal(result.exitCode,1);assert.equal(success(result),undefined);
 assert.ok(result.errors.some(message=>message.includes('workspace made a mutation')));
});
