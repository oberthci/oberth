import {ruleChecks} from './rule-checks.mjs';
import {vendorGlyphs} from './vendor-glyphs.mjs';
import {agentsListStatus} from './agents-list-status.mjs';
import {agentsList} from './agents-list.mjs';
import {narrowViewport} from './narrow-viewport.mjs';
import {sharedTabs} from './shared-tabs.mjs';
import {polish} from './polish.mjs';
import {issueTabs} from './issue-tabs.mjs';
import {noticeHold} from './notice-hold.mjs';
import {issueAll} from './issue-all.mjs';
import {issueFollowup} from './issue-followup.mjs';
import {pagesDesign} from './pages.mjs';
import {issueLease} from './issue-lease.mjs';
import {issueHolder} from './issue-holder.mjs';
import {issueRefresh,issueProgress} from './issue-refresh.mjs';
import {milestoneSegments} from './milestone-segments.mjs';
import {uiNits} from './ui-nits.mjs';
import {relativeTimes} from './relative-times.mjs';
import {writeFile} from 'node:fs/promises';
import {launch,step,check,withStepScope,assertBrowserEvents} from './cdp.mjs';
import {issueR2} from './issue-r2.mjs';
import {issuesFollowup} from './issues-followup.mjs';
import {issueViews} from './issue-views.mjs';
import {behavior} from './behavior.mjs';
import {parallel} from './parallel.mjs';
import {captures} from './captures.mjs';
import {runMessages} from './run-messages.mjs';
import {runViews} from './run-views.mjs';
import {runReasons} from './run-reasons.mjs';
import {runHeader} from './run-header.mjs';
import {runReview} from './run-review.mjs';
import {runDesignA} from './run-design-a.mjs';
import {busy} from './busy.mjs';
import {statusSettings} from './status-settings.mjs';
import {holdStats} from './hold-stats.mjs';
import {repositories} from './repositories.mjs';
import {selectedWorkflow} from './selected-workflow.mjs';
import {liveness} from './liveness.mjs';
import {startingRun} from './starting-run.mjs';
import {progress} from './progress.mjs';
import {listRows} from './list-rows.mjs';
import {runRows} from './run-rows.mjs';
import {eventReads} from './event-reads.mjs';
import {liveEvents} from './live-events.mjs';
import {panelState} from './panel-state.mjs';
import {waitingLog} from './waiting-log.mjs';
import {waitingPace} from './waiting-pace.mjs';
import {upstreams} from './upstreams.mjs';
import {upgrade} from './upgrade.mjs';
import {assistedSteps} from './assisted-steps.mjs';
import {heldLog} from './held-log.mjs';
import {logPane} from './log-pane.mjs';
import {logHandoff} from './log-handoff.mjs';
import {statusPills} from './status-pills.mjs';
import {oneLineRows,assertWorkspaceReads} from './one-line-rows.mjs';
import {browserLanes,browserLaneSelection,assertBrowserLaneCoverage} from './suite-lanes.mjs';
import {stableHeader} from './stable-header.mjs';
import {holdRelease} from './hold-release.mjs';
import {milestoneView} from './milestone-view.mjs';
import {milestonePicker} from './milestone-picker.mjs';

import {mkdir,rm} from 'node:fs/promises';
import {runLaneQueue} from './lane-queue.mjs';
import {browserWorkers} from './browser-workers.mjs';

const timings=[],jobs=[],requests=[],failures=[],reported=new Map();
const artifacts=process.env.OBERTH_UI_ARTIFACTS;
let selection,workspaceFailure;
function reportFailure(name,error) {
 const seen=reported.get(name)||new Set();if(seen.has(error))return;seen.add(error);reported.set(name,seen);
 failures.push({name,message:error?.message||String(error),stack:error?.stack});
 // Write now: a later hang or crash must not hide this failure. ui-check.sh lists stderr at the end.
 console.error('ui-browser: FAIL ('+name+': '+String(error?.message||error).replace(/\s+/g,' ')+')');
}
function auditWorkspace(reads) {
 try{assertWorkspaceReads({requests:reads});}
 catch(error){workspaceFailure ||= error;reportFailure('workspaceAudit',workspaceFailure);}
}
function included(name) {
 if(!selection)return true;
 check(selection.all.has(name),'unregistered browser lane '+name);
 return selection.names.has(name);
}
function checked(name,task) {
 if(!included(name))return;
 const job={name,task,result:undefined};jobs.push(job);return {job};
}
const withoutClient=new Set(['noticeHold','holdRelease','heldLog','progress','panelState','waitingLog','waitingPace','busy']);
function recordTiming(name,started) {
 const seconds=(Date.now()-started)/1000;timings.push({name,seconds});console.log('UI lane '+name+': '+seconds.toFixed(2)+'s');
}
async function execute(group) {
 const clients=[];
 await withStepScope(group[0].name,async()=>{
  let client,completed=0;const launched=Date.now();
  try {
   if(!withoutClient.has(group[0].name))client=await launch({artifacts:artifacts+'/'+group[0].name});
   for(const job of group){
    const started=Date.now();
    try{
     step(job.name);
     if(job.name==='repositories')await client.loaded('/runs','#main');
     job.result=await job.task(client);
    }catch(error){reportFailure(job.name,error);}
    finally{completed++;recordTiming(job.name,started);}
   }
  }catch(error){
   reportFailure(group[0].name,error);
   for(const job of group.slice(completed))recordTiming(job.name,launched);
  }finally{
   await finishClients(clients,group[0].name);
  }
 },clients);
}
async function finishClients(clients,name) {
 for(const owned of clients){
  try{await owned.close();owned.checkFatal();assertBrowserEvents(owned.events,owned.origin);}
  catch(error){reportFailure(name,error);}
  requests.push(...owned.requests);
 }
}

// v0.30.49's main/auxiliary scheduling, including its audit checkpoint and
// shared main client. Keep this on fractional-CPU shards; the host uses the queue.
async function executeReleasedShard(checkpoint) {
 const auxiliary=new Set(['narrowViewport','sharedTabs','noticeHold','issueTabs','holdRelease','heldLog','logPane','progress','panelState','waitingLog','waitingPace']);
 let background=Promise.resolve(),main,generation=0;
 const mainClients=[];
 const closeMain=async()=>{await finishClients(mainClients.splice(0),'main');main=undefined;};
 async function runMain(job) {
  const clients=[];let failed=false;const started=Date.now();
  await withStepScope(job.name,async()=>{
   try {
    if(!main)main=await launch({artifacts:artifacts+'/main-'+generation++});
    job.result=await job.task(main);
   }catch(error){failed=true;reportFailure(job.name,error);}
   finally{recordTiming(job.name,started);}
  },clients);
  // The first launch belongs to the shared main lifetime; nested clients keep
  // their per-call lifetime and are audited after that call.
  if(!mainClients.length&&main){mainClients.push(main);clients.splice(clients.indexOf(main),1);}
  await finishClients(clients,job.name);
  if(failed)await closeMain();
 }
 try {
  for(const [index,job] of jobs.entries()) {
   if(index===checkpoint){
    await background;
    if(!selection.names.has('oneLineRows'))auditWorkspace([...requests,...(main?.requests||[])]);
   }
   if(auxiliary.has(job.name))background=background.then(()=>execute([job])).catch(error=>reportFailure(job.name,error));
   else if(job.name==='busy'){await background;await closeMain();await execute([job]);}
   else await runMain(job);
  }
  await background;
 }finally{await background;await closeMain();}
}

function resolveResult(value){
 if(value?.job)return value.job.result;
 return Array.isArray(value)?value.map(resolveResult):value;
}
try {
 await mkdir(artifacts,{recursive:true});
 await rm(artifacts+'/failures.json',{force:true});

 step('browser behavior assertions');
 const only=process.argv.find(arg=>arg.startsWith('--only='))?.slice(7);
 selection=browserLaneSelection(process.argv.slice(2));
 if(only)check([
  'agents-list',
  'agents-list-status',
  'assisted-steps',
  'captures',
  'event-reads',
  'held-log',
  'hold-release',
  'hold-stats',
  'issue-all',
  'issue-followup',
  'issue-holder',
  'issue-lease',
  'issue-progress',
  'issue-refresh',
  'issue-tabs',
  'issue-views',
  'issues-followup',
  'list-rows',
  'live-events',
  'liveness',
  'log-handoff',
  'log-pane',
  'milestone-picker',
  'milestone-segments',
  'milestone-view',
  'narrow-viewport',
  'notice-hold',
  'one-line-rows',
  'pages',
  'panel-state',
  'polish',
  'progress',
  'relative-times',
  'repositories',
  'rule-checks',
  'run-design-a',
  'run-header',
  'run-messages',
  'run-reasons',
  'run-review',
  'run-rows',
  'run-views',
  'shared-tabs',
  'stable-header',
  'starting-run',
  'status-pills',
  'ui-nits',
  'upgrade',
  'upstreams',
  'vendor-glyphs',
  'waiting-log',
  'waiting-pace',
 ].includes(only),'unknown browser check '+only);
 const result={};
 if(!only||only==='rule-checks')result.ruleChecks=await checked('ruleChecks',client=>ruleChecks(client));
 if(!only||only==='vendor-glyphs')result.vendorGlyphs=await checked('vendorGlyphs',client=>vendorGlyphs(client));
 if(!only||only==='agents-list-status')result.agentsListStatus=await checked('agentsListStatus',client=>agentsListStatus(client));
 if(!only||only==='agents-list')result.agentsList=await checked('agentsList',client=>agentsList(client));
 if(!only||only==='run-review')result.runReview=await checked('runReview',client=>runReview(client));
 if(!only||only==='run-reasons')result.runReasons=await checked('runReasons',client=>runReasons(client));
 if(!only||only==='run-design-a')result.runDesignA=await checked('runDesignA',client=>runDesignA(client));
 if(!only||only==='narrow-viewport')result.narrowViewport=await checked('narrowViewport',client=>narrowViewport(client));
 if(!only||only==='shared-tabs')result.sharedTabs=await checked('sharedTabs',client=>sharedTabs(client));
 if(!only||only==='polish')result.polish=await checked('polish',client=>polish(client));
 if(!only||only==='notice-hold')result.noticeHold=await checked('noticeHold',()=>noticeHold());
 if(!only||only==='issue-tabs')result.issueTabs=await checked('issueTabs',client=>issueTabs(client));
 if(!only||only==='issue-lease')result.issueLease=await checked("issueLease", client=>issueLease(client));
 if(!only||only==='relative-times')result.relativeTimes=await checked("relativeTimes", client=>relativeTimes(client));
 if(!only||only==='issue-all')result.issueAll=await checked("issueAll", client=>issueAll(client));
 if(!only||only==='issue-followup')result.issueFollowup=await checked("issueFollowup", client=>issueFollowup(client));
 if(!only||only==='pages')result.pages=await checked("pagesDesign", client=>pagesDesign(client));
 if(!only||only==='milestone-segments')result.milestoneSegments=await checked("milestoneSegments", client=>milestoneSegments(client));
 if(!only||only==='issue-refresh')result.issueRefresh=await checked("issueRefresh", client=>issueRefresh(client));
 if(!only||only==='issue-progress')result.issueProgress=await checked("issueProgress", client=>issueProgress(client));
 if(!only||only==='ui-nits')result.uiNits=await checked("uiNits", client=>uiNits(client));
 if(!only||only==='run-messages')result.runMessages=await checked("runMessages", client=>runMessages(client));
 if(!only||only==='run-views')result.runViews=await checked("runViews", client=>runViews(client));
 if(!only||only==='issues-followup')result.issuesFollowup=await checked("issuesFollowup", client=>issuesFollowup(client));
 if(!only||only==='issue-views'){result.issueR2=await checked("issueR2", client=>issueR2(client));result.issueViews=await checked("issueViews", client=>issueViews(client));}
 if(!only||only==='milestone-picker')result.milestonePicker=await checked("milestonePicker", client=>milestonePicker(client));
 if(!only||only==='milestone-view')result.milestoneView=await checked("milestoneView", client=>milestoneView(client));
 if(!only||only==='hold-stats'||only==='ui-nits')result.holdStats=await checked("holdStats", client=>holdStats(client));
 if(!only||only==='hold-release')result.holdRelease=await checked('holdRelease',()=>holdRelease());
 if(only==='repositories'){result.repositories=await checked("repositories", client=>repositories(client));}
 const releasedCheckpoint=jobs.length;
 if(!only||only==='one-line-rows')result.oneLineRows=await checked("oneLineRows", client=>oneLineRows(client));
 if(!only||only==='list-rows')result.listRows=await checked("listRows", client=>listRows(client));
 if(!only||only==='held-log')result.heldLog=await checked('heldLog',()=>heldLog());
 if(!only||only==='log-pane')result.logPane=await checked('logPane',client=>logPane(client));
 if(!only||only==='log-handoff')result.logHandoff=await checked("logHandoff", client=>logHandoff(client));
 if(only==='upstreams')result.upstreams=await checked("upstreams", client=>upstreams(client));
 if(!only||only==='assisted-steps')result.assistedSteps=await checked("assistedSteps", client=>assistedSteps(client));
 if(!only||only==='status-pills'){step('equal status pills');result.statusPills=await checked("statusPills", client=>statusPills(client));}
 if(!only||only==='stable-header'){step('stable header and summary disclosures');result.stableHeader=await checked("stableHeader", client=>stableHeader(client));}
 if(!only||only==='upgrade')result.upgrade=await checked("upgrade", client=>upgrade(client));
 if(!only||only==='event-reads')result.eventReads=await checked("eventReads", client=>eventReads(client));
 if(!only||only==='live-events')result.liveEvents=await checked("liveEvents", client=>liveEvents(client));
 if(!only||only==='starting-run'){result.startingRun=[];for(const path of ['prepare',''])result.startingRun.push(await checked("startingRun", client=>startingRun(client,path)));}
 if(!only||only==='progress')result.progress=await checked('progress',()=>progress());
 if(!only||only==='panel-state')result.panelState=await checked('panelState',()=>panelState());
 if(!only||only==='waiting-log')result.waitingLog=await checked('waitingLog',()=>waitingLog());
 if(!only||only==='waiting-pace')result.waitingPace=await checked('waitingPace',()=>waitingPace());
 if(!only||only==='liveness')result.liveness=await checked("liveness", client=>liveness(client));
 if(only==='run-header')result.runHeader=await checked("runHeader", client=>runHeader(client));
 if(only==='captures')result.captures=await checked("captures", client=>captures(client));
 if(only==='issue-holder')result.issueHolder=await checked("issueHolder", client=>issueHolder(client));
 if(!only||only==='run-rows')result.runRows=await checked("runRows", client=>runRows(client));
 if(!only)result.behavior=await checked("behavior", client=>behavior(client));
 if(!only){step('selected workflow views');result.selectedWorkflow=await checked("selectedWorkflow", client=>selectedWorkflow(client));}
 if(!process.argv.includes('--behavior-only')&&!only){step('effective settings');result.settings=await checked("statusSettings", client=>statusSettings(client));step('compact run header');result.runHeader=await checked("runHeader", client=>runHeader(client));step('parallel plan groups');result.parallel=await checked("parallel", client=>parallel(client));step('browser captures and assertions');result.captures=await checked("captures", client=>captures(client));step('repository strips');result.repositories=await checked("repositories", client=>repositories(client));}
 if(!only)result.upstreams=await checked("upstreams", client=>upstreams(client));
 if(!process.argv.includes('--behavior-only')&&!only)result.busy=await checked('busy',()=>busy());
 if(selection&&browserWorkers()===1)await executeReleasedShard(releasedCheckpoint);
 else {
 // Group repeated invocations so both starting-run paths retain one client.
 const groups=[];
 for(const job of jobs){const group=groups.find(items=>items[0].name===job.name);if(group)group.push(job);else groups.push([job]);}
 if(!only){const weight=new Map(browserLanes.map(lane=>[lane.name,lane.seconds*lane.calls]));groups.sort((a,b)=>(weight.get(b[0].name)||1)-(weight.get(a[0].name)||1));}
 const busyGroups=groups.filter(group=>group[0].name==='busy');
 for(const [batch,workers] of [[groups.filter(group=>group[0].name!=='busy'),only?1:browserWorkers()],[busyGroups,1]]){
  const outcomes=await runLaneQueue(batch,workers,execute);
  outcomes.forEach((outcome,index)=>{if(outcome.status==='rejected')reportFailure(batch[index][0].name,outcome.reason);});
 }
 }
 auditWorkspace(requests);
 if(!only)try{assertBrowserLaneCoverage(timings,selection,process.argv.includes('--behavior-only'));}catch(error){reportFailure('inventory',error);}
 for(const [key,value] of Object.entries(result))result[key]=resolveResult(value);
 if(selection)for(const [key,value] of Object.entries(result))if(value===undefined||Array.isArray(value)&&value.every(item=>item===undefined))delete result[key];
 await writeFile(artifacts+'/lane-timings.json',JSON.stringify(timings,null,2)+'\n');
 if(!failures.length)await writeFile(artifacts+'/checks.json',JSON.stringify(result,null,2)+'\n');
}catch(error){reportFailure('suite',error);}
if(failures.length){
 try{if(jobs.length)await writeFile(artifacts+'/failures.json',JSON.stringify(failures,null,2)+'\n');}
 catch(error){reportFailure('artifacts',error);}
 process.exitCode=1;
}
