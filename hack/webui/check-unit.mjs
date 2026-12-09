import {readFile,writeFile,mkdtemp,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {execFileSync} from 'node:child_process';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const source=await readFile(new URL('./check.mjs',import.meta.url),'utf8');
const selections={
 'assisted-steps':['assistedSteps'],
 'containers':['containersFit'],
 'event-reads':['eventReads'],
 'held-log':['heldLog'],
 'hold-release':['holdRelease'],
 'hold-stats':['holdStats'],
 'issue-progress':['issueProgress'],
 'issue-refresh':['issueRefresh'],
 'issue-views':['issueR2','issueViews'],
 'issues-followup':['issuesFollowup'],
 'list-rows':['listRows'],
 'live-events':['liveEvents'],
 'liveness':['liveness'],
 'log-handoff':['logHandoff'],
 'milestone-picker':['milestonePicker'],
 'milestone-segments':['milestoneSegments'],
 'milestone-view':['milestoneView'],
 'one-line-rows':['oneLineRows'],
 'pages':['pagesDesign'],
 'panel-state':['panelState'],
 'progress':['progress'],
 'repositories':['repositories'],
 'run-header':['runHeader'],
 'run-rows':['runRows'],
 'run-views':['runViews'],
 'stable-header':['stableHeader'],
 'starting-run':['startingRun','startingRun'],
 'status-pills':['statusPills'],
 'ui-nits':['uiNits','holdStats'],
 'upgrade':['upgrade'],
 'upstreams':['upstreams'],
 'waiting-log':['waitingLog'],
 'waiting-pace':['waitingPace'],
};
const full=[
 'pagesDesign',
 'milestoneSegments',
 'issueRefresh',
 'issueProgress',
 'uiNits',
 'runViews',
 'issuesFollowup',
 'issueR2',
 'issueViews',
 'milestonePicker',
 'milestoneView',
 'holdStats',
 'holdRelease',
 'oneLineRows',
 'listRows',
 'heldLog',
 'logHandoff',
 'assistedSteps',
 'statusPills',
 'stableHeader',
 'upgrade',
 'eventReads',
 'liveEvents',
 'startingRun',
 'startingRun',
 'progress',
 'panelState',
 'waitingLog',
 'waitingPace',
 'liveness',
 'containersFit',
 'runRows',
 'behavior',
 'selectedWorkflow',
 'statusSettings',
 'runHeader',
 'parallel',
 'captures',
 'repositories',
 'upstreams',
 'busy',
];
const behavior=full.filter(name=>!['statusSettings','runHeader','parallel','captures','repositories','busy'].includes(name));
const withoutClient=new Set(['holdRelease','heldLog','progress','panelState','waitingLog','waitingPace','busy']);

async function run(args=[],text=source) {
 const calls=[],events=[],errors=[],writes=[];
 const client={artifacts:'/artifacts',loaded:async(...args)=>events.push(['loaded',...args]),
  checkFatal:()=>events.push(['fatal']),close:async()=>events.push(['close'])};
 const box={process:{argv:['node','check.mjs',...args]},console:{log(){},error:message=>errors.push(message)}};
 const imports=[...text.matchAll(/^import \{([^}]+)\} from .+;$/gm)];
 for(const match of imports)for(const name of match[1].split(','))box[name]=async(...args)=>{
  assert.deepEqual(args,withoutClient.has(name)?[]:name==='startingRun'?[client,calls.filter(c=>c==='startingRun').length?'':'prepare']:[client]);
  calls.push(name);return name;
 };
 Object.assign(box,{launch:async()=>{events.push(['launch']);return client;},step:()=>{},
  check:(ok,message)=>assert.ok(ok,message),writeFile:async(path,data)=>writes.push([path,JSON.parse(data)])});
 await vm.runInNewContext('(async()=>{'+text.replace(/^import .+;$/gm,'')+'})()',box);
 return {calls,events,errors,writes,exitCode:box.process.exitCode};
}

test('full, behavior-only and empty selection retain dispatch order and artifacts',async()=>{
 for(const [args,expected] of [[[],full],[['--behavior-only'],behavior],[['--only='],full]]){
  const result=await run(args);assert.deepEqual(result.errors,[]);assert.deepEqual(result.calls,expected);
  assert.deepEqual(result.events,[['launch'],['fatal'],['close'],['close']]);
  assert.equal(result.writes[0][0],'/artifacts/checks.json');
  assert.deepEqual(Object.values(result.writes[0][1]).flat(),expected);
  assert.deepEqual(result.writes[0][1].startingRun,['startingRun','startingRun']);
 }
});
test('every existing --only name keeps its checks, including compound selections',async()=>{
 for(const [name,expected] of Object.entries(selections))for(const flags of [[],['--behavior-only']]){
  const result=await run(['--only='+name,...flags]);
  assert.deepEqual(result.errors,[],name);assert.deepEqual(result.calls,expected,name);
  assert.deepEqual(Object.values(result.writes[0][1]).flat(),expected,name);
  assert.deepEqual(result.events,[['launch'],...(name==='repositories'?[['loaded','/runs','#main']]:[]),['fatal'],['close'],['close']],name);
 }
 assert.deepEqual((await run(['--only=pages','--only=invalid'])).calls,['pagesDesign']);
});
test('unknown browser checks are refused without dispatch or artifacts',async()=>{
 for(const name of ['invalid','behavior','busy','Pages']){
  const result=await run(['--only='+name]);
  assert.equal(result.exitCode,1);assert.deepEqual(result.calls,[]);assert.deepEqual(result.writes,[]);
  assert.match(result.errors[0],new RegExp('unknown browser check '+name));
  assert.deepEqual(result.events,[['launch'],['close']]);
 }
});
test('allowlist stays sorted with one name per line',()=>{
 const list=source.match(/if\(only\)check\(\[([\s\S]*?)\]\.includes\(only\)/)[1];
 assert.deepEqual(list.trim().split('\n').map(line=>line.trim()),Object.keys(selections).map(name=>"'"+name+"',"));
});
test('two branches adding different checks merge cleanly and both names dispatch',async()=>{
 const directory=await mkdtemp(join(tmpdir(),'browser-check-merge-'));
 const env={...process.env,GIT_AUTHOR_NAME:'dima',GIT_AUTHOR_EMAIL:'yellowmegaman@gmail.com',
  GIT_COMMITTER_NAME:'dima',GIT_COMMITTER_EMAIL:'yellowmegaman@gmail.com'};
 const git=(...args)=>execFileSync('git',['-C',directory,...args],{env,encoding:'utf8'}).trim();
 try {
  git('init','-q');
  await writeFile(join(directory,'check.mjs'),source);
  git('add','.');git('commit','-qm','Base browser checks');const base=git('rev-parse','HEAD');
  const branches=[];
  for(const [anchor,name,fn,importLine] of [
   ['containers','containers-extra','containersExtra',"import {containersFit} from './containers.mjs';"],
   ['waiting-log','waiting-extra','waitingExtra',"import {waitingLog} from './waiting-log.mjs';"],
  ]){
   git('checkout','-q','--detach',base);
   const allow=source.match(new RegExp("[ \\t]*'"+anchor+"',"))[0];
   const dispatch=source.split('\n').find(line=>line.startsWith(" if(!only||only==='"+anchor+"')"));
   assert.ok(dispatch);
   const added=source.replace(allow,allow.replace("'"+anchor+"',","'"+name+"',")+'\n'+allow)
    .replace(importLine,"import {"+fn+"} from './"+name+".mjs';\n"+importLine)
    .replace(dispatch," if(!only||only==='"+name+"')result."+fn+'=await checked("'+fn+'", () => '+fn+'(client));\n'+dispatch);
   await writeFile(join(directory,'check.mjs'),added);
   await writeFile(join(directory,name+'.mjs'),'export async function '+fn+'(client) { return client; }\n');
   git('add','.');git('commit','-qm','Add '+name);branches.push(git('rev-parse','HEAD'));
  }
  const tree=git('merge-tree','--write-tree',...branches).split('\n')[0];
  const merged=git('show',tree+':check.mjs');
  for(const [name,fn] of [['containers-extra','containersExtra'],['waiting-extra','waitingExtra']]){
   assert.match(git('show',tree+':'+name+'.mjs'),new RegExp('export async function '+fn));
   const result=await run(['--only='+name],merged);assert.deepEqual(result.errors,[]);assert.deepEqual(result.calls,[fn]);
  }
 } finally {await rm(directory,{recursive:true});}
});
