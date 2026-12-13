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
import {browserLaneSelection,assertBrowserLaneCoverage} from './suite-lanes.mjs';
import {stableHeader} from './stable-header.mjs';
import {holdRelease} from './hold-release.mjs';
import {milestoneView} from './milestone-view.mjs';
import {milestonePicker} from './milestone-picker.mjs';

const timings=[],pending=[],isolatedRequests=[];
let background=Promise.resolve(),client,selection;
const reported=new Set();
function reportFailure(error) {
 if(reported.has(error))return;
 reported.add(error);console.error('ui-browser: FAIL ('+error.message+')');process.exitCode=1;
}
function included(name) {
 if(!selection)return true;
 check(selection.all.has(name),'unregistered browser lane '+name);
 return selection.names.has(name);
}
async function checked(name, task) {
 if(!included(name))return;
 return withStepScope(name,async()=>{
  const started=Date.now();
  try { return await task(); } catch(error) { error.message = name + ": " + error.message; throw error; }
  finally {
   const seconds=(Date.now()-started)/1000;
   timings.push({name,seconds});
   console.log('UI lane '+name+': '+seconds.toFixed(2)+'s');
  }
 });
}

// One auxiliary lane at a time. Shared-page checks get a fresh browser/server;
// lifecycle checks already own theirs. Never share a CDP session or fixture.
function enqueue(name, task, ownsClient=false) {
 if(!included(name))return;
 const run=()=>checked(name,async()=>{
  if(!ownsClient)return task();
  const isolated=await launch({artifacts:client.artifacts+'/'+name});
  isolatedRequests.push(isolated.requests);
  let result;
  try {result=await task(isolated);}
  finally {await isolated.close();}
  isolated.checkFatal();
  assertBrowserEvents(isolated.events,isolated.origin);
  return result;
 });
 const promise=background.then(run,run);
 background=promise;
 pending.push(promise);
 // The result is joined below; observe early failures without dropping them.
 promise.catch(()=>{});
 return {pending:promise};
}
try {
 client=await launch();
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
 if(!only||only==='rule-checks')result.ruleChecks=await checked('ruleChecks',()=>ruleChecks(client));
 if(!only||only==='vendor-glyphs')result.vendorGlyphs=await checked('vendorGlyphs',()=>vendorGlyphs(client));
 if(!only||only==='agents-list-status')result.agentsListStatus=await checked('agentsListStatus',()=>agentsListStatus(client));
 if(!only||only==='agents-list')result.agentsList=await checked('agentsList',()=>agentsList(client));
 if(!only||only==='run-review')result.runReview=await checked('runReview',()=>runReview(client));
 if(!only||only==='run-reasons')result.runReasons=await checked('runReasons',()=>runReasons(client));
 if(!only||only==='run-design-a')result.runDesignA=await checked('runDesignA',()=>runDesignA(client));
 if(!only||only==='narrow-viewport')result.narrowViewport=only?await checked('narrowViewport',()=>narrowViewport(client)):enqueue('narrowViewport',narrowViewport,true);
 if(!only||only==='shared-tabs')result.sharedTabs=only?await checked('sharedTabs',()=>sharedTabs(client)):enqueue('sharedTabs',sharedTabs,true);
 if(!only||only==='polish')result.polish=await checked('polish',()=>polish(client));
 if(!only||only==='notice-hold')result.noticeHold=only?await checked('noticeHold',()=>noticeHold()):enqueue('noticeHold',noticeHold);
 if(!only||only==='issue-tabs')result.issueTabs=only?await checked('issueTabs',()=>issueTabs(client)):enqueue('issueTabs',issueTabs,true);
 if(!only||only==='issue-lease')result.issueLease=await checked("issueLease", () => issueLease(client));
 if(!only||only==='relative-times')result.relativeTimes=await checked("relativeTimes", () => relativeTimes(client));
 if(!only||only==='issue-all')result.issueAll=await checked("issueAll", () => issueAll(client));
 if(!only||only==='issue-followup')result.issueFollowup=await checked("issueFollowup", () => issueFollowup(client));
 if(!only||only==='pages')result.pages=await checked("pagesDesign", () => pagesDesign(client));
 if(!only||only==='milestone-segments')result.milestoneSegments=await checked("milestoneSegments", () => milestoneSegments(client));
 if(!only||only==='issue-refresh')result.issueRefresh=await checked("issueRefresh", () => issueRefresh(client));
 if(!only||only==='issue-progress')result.issueProgress=await checked("issueProgress", () => issueProgress(client));
 if(!only||only==='ui-nits')result.uiNits=await checked("uiNits", () => uiNits(client));
 if(!only||only==='run-messages')result.runMessages=await checked("runMessages", () => runMessages(client));
 if(!only||only==='run-views')result.runViews=await checked("runViews", () => runViews(client));
 if(!only||only==='issues-followup')result.issuesFollowup=await checked("issuesFollowup", () => issuesFollowup(client));
 if(!only||only==='issue-views'){result.issueR2=await checked("issueR2", () => issueR2(client));result.issueViews=await checked("issueViews", () => issueViews(client));}
 if(!only||only==='milestone-picker')result.milestonePicker=await checked("milestonePicker", () => milestonePicker(client));
 if(!only||only==='milestone-view')result.milestoneView=await checked("milestoneView", () => milestoneView(client));
 if(!only||only==='hold-stats'||only==='ui-nits')result.holdStats=await checked("holdStats", () => holdStats(client));
 if(!only||only==='hold-release')result.holdRelease=only?await checked('holdRelease',()=>holdRelease()):enqueue('holdRelease',holdRelease);
 if(only==='repositories'){await client.loaded('/runs','#main');result.repositories=await checked("repositories", () => repositories(client));}
 // Preserve the cumulative request audit in oneLineRows across the moved clients.
 // Finish prior auxiliary reads before taking the same audit checkpoint.
 if(!only){await background;client.requests.push(...isolatedRequests.flat());if(selection&&!selection.names.has('oneLineRows'))assertWorkspaceReads(client);}
 if(!only||only==='one-line-rows')result.oneLineRows=await checked("oneLineRows", () => oneLineRows(client));
 if(!only||only==='list-rows')result.listRows=await checked("listRows", () => listRows(client));
 if(!only||only==='held-log')result.heldLog=only?await checked('heldLog',()=>heldLog()):enqueue('heldLog',heldLog);
 if(!only||only==='log-pane')result.logPane=only?await checked('logPane',()=>logPane(client)):enqueue('logPane',logPane,true);
 if(!only||only==='log-handoff')result.logHandoff=await checked("logHandoff", () => logHandoff(client));
 if(only==='upstreams')result.upstreams=await checked("upstreams", () => upstreams(client));
 if(!only||only==='assisted-steps')result.assistedSteps=await checked("assistedSteps", () => assistedSteps(client));
 if(!only||only==='status-pills'){step('equal status pills');result.statusPills=await checked("statusPills", () => statusPills(client));}
 if(!only||only==='stable-header'){step('stable header and summary disclosures');result.stableHeader=await checked("stableHeader", () => stableHeader(client));}
 if(!only||only==='upgrade')result.upgrade=await checked("upgrade", () => upgrade(client));
 if(!only||only==='event-reads')result.eventReads=await checked("eventReads", () => eventReads(client));
 if(!only||only==='live-events')result.liveEvents=await checked("liveEvents", () => liveEvents(client));
 if(!only||only==='starting-run'){result.startingRun=[];for(const path of ['prepare',''])result.startingRun.push(await checked("startingRun", () => startingRun(client,path)));}
 if(!only||only==='progress')result.progress=only?await checked('progress',()=>progress()):enqueue('progress',progress);
 if(!only||only==='panel-state')result.panelState=only?await checked('panelState',()=>panelState()):enqueue('panelState',panelState);
 if(!only||only==='waiting-log')result.waitingLog=only?await checked('waitingLog',()=>waitingLog()):enqueue('waitingLog',waitingLog);
 if(!only||only==='waiting-pace')result.waitingPace=only?await checked('waitingPace',()=>waitingPace()):enqueue('waitingPace',waitingPace);
 if(!only||only==='liveness')result.liveness=await checked("liveness", () => liveness(client));
 if(only==='run-header')result.runHeader=await checked("runHeader", () => runHeader(client));
 if(only==='captures')result.captures=await checked("captures", () => captures(client));
 if(only==='issue-holder')result.issueHolder=await checked("issueHolder", () => issueHolder(client));
 if(!only||only==='run-rows')result.runRows=await checked("runRows", () => runRows(client));
 if(!only)result.behavior=await checked("behavior", () => behavior(client));
 if(!only){step('selected workflow views');result.selectedWorkflow=await checked("selectedWorkflow", () => selectedWorkflow(client));}
 if(!process.argv.includes('--behavior-only')&&!only){step('effective settings');result.settings=await checked("statusSettings", () => statusSettings(client));step('compact run header');result.runHeader=await checked("runHeader", () => runHeader(client));step('parallel plan groups');result.parallel=await checked("parallel", () => parallel(client));step('browser captures and assertions');result.captures=await checked("captures", () => captures(client));step('repository strips');result.repositories=await checked("repositories", () => repositories(client));}
 if(!only)result.upstreams=await checked("upstreams", () => upstreams(client));
 // Resolve in dispatch order so checks.json retains its existing schema/order.
 for(const [key,value] of Object.entries(result))if(value?.pending)result[key]=await value.pending;
 client.checkFatal();
 await client.close();
 if(!process.argv.includes('--behavior-only')&&!only){step('busy server');result.busy=await checked("busy", () => busy());}
 if(!only)assertBrowserLaneCoverage(timings,selection,process.argv.includes('--behavior-only'));
 if(selection)for(const [key,value] of Object.entries(result))if(value===undefined||Array.isArray(value)&&value.every(item=>item===undefined))delete result[key];
 await writeFile(client.artifacts+'/checks.json',JSON.stringify(result,null,2)+'\n');
 await writeFile(client.artifacts+'/lane-timings.json',JSON.stringify(timings,null,2)+'\n');
 console.log('UI browser assertions passed. Artifacts: '+client.artifacts);
} catch(error){reportFailure(error);}
finally{
 for(const outcome of await Promise.allSettled(pending))if(outcome.status==='rejected')reportFailure(outcome.reason);
 try{await client?.close();}catch(error){reportFailure(error);}
}
