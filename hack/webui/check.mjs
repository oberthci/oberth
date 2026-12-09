import {issueRefresh,issueProgress} from './issue-refresh.mjs';
import {milestoneSegments} from './milestone-segments.mjs';
import {writeFile} from 'node:fs/promises';
import {launch,step,check} from './cdp.mjs';
import {issueR2} from './issue-r2.mjs';
import {issuesFollowup} from './issues-followup.mjs';
import {issueViews} from './issue-views.mjs';
import {behavior} from './behavior.mjs';
import {parallel} from './parallel.mjs';
import {captures} from './captures.mjs';
import {runHeader} from './run-header.mjs';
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
import {containersFit} from './containers.mjs';
import {eventReads} from './event-reads.mjs';
import {liveEvents} from './live-events.mjs';
import {panelState} from './panel-state.mjs';
import {waitingLog} from './waiting-log.mjs';
import {waitingPace} from './waiting-pace.mjs';
import {upstreams} from './upstreams.mjs';
import {upgrade} from './upgrade.mjs';
import {assistedSteps} from './assisted-steps.mjs';
import {heldLog} from './held-log.mjs';
import {logHandoff} from './log-handoff.mjs';
import {statusPills} from './status-pills.mjs';
import {oneLineRows} from './one-line-rows.mjs';
import {stableHeader} from './stable-header.mjs';
import {holdRelease} from './hold-release.mjs';
import {milestoneView} from './milestone-view.mjs';
import {milestonePicker} from './milestone-picker.mjs';
import {uiNits} from './ui-nits.mjs';

let client;
try {
 client=await launch();
 step('browser behavior assertions');
 const only=process.argv.find(arg=>arg.startsWith('--only='))?.slice(7);
 if(only)check(['milestone-segments','issue-refresh','issue-progress','issues-followup','issue-views','ui-nits','milestone-picker','milestone-view','hold-stats','hold-release','repositories','one-line-rows','list-rows','log-handoff','held-log','upstreams','assisted-steps','status-pills','stable-header','starting-run','liveness','run-header','run-rows','containers','progress','event-reads','live-events','panel-state','waiting-log','waiting-pace','upgrade'].includes(only),'unknown browser check '+only);
 const result={};
 if(!only||only==='milestone-segments')result.milestoneSegments=await milestoneSegments(client);
 if(!only||only==='issue-refresh')result.issueRefresh=await issueRefresh(client);
 if(!only||only==='issue-progress')result.issueProgress=await issueProgress(client);
 if(!only||only==='issues-followup')result.issuesFollowup=await issuesFollowup(client);
 if(!only||only==='issue-views'){result.issueR2=await issueR2(client);result.issueViews=await issueViews(client);}
 if(!only||only==='ui-nits')result.uiNits=await uiNits(client);
 if(!only||only==='milestone-picker')result.milestonePicker=await milestonePicker(client);
 if(!only||only==='milestone-view')result.milestoneView=await milestoneView(client);
 if(!only||only==='hold-stats'||only==='ui-nits')result.holdStats=await holdStats(client);
 if(!only||only==='hold-release')result.holdRelease=await holdRelease();
 if(only==='repositories'){await client.loaded('/runs','#main');result.repositories=await repositories(client);}
 if(!only||only==='one-line-rows')result.oneLineRows=await oneLineRows(client);
 if(!only||only==='list-rows')result.listRows=await listRows(client);
 if(!only||only==='held-log')result.heldLog=await heldLog();
 if(!only||only==='log-handoff')result.logHandoff=await logHandoff(client);
 if(only==='upstreams')result.upstreams=await upstreams(client);
 if(!only||only==='assisted-steps')result.assistedSteps=await assistedSteps(client);
 if(!only||only==='status-pills'){step('equal status pills');result.statusPills=await statusPills(client);}
 if(!only||only==='stable-header'){step('stable header and summary disclosures');result.stableHeader=await stableHeader(client);}
 if(!only||only==='upgrade')result.upgrade=await upgrade(client);
 if(!only||only==='event-reads')result.eventReads=await eventReads(client);
 if(!only||only==='live-events')result.liveEvents=await liveEvents(client);
 if(!only||only==='starting-run'){result.startingRun=[];for(const path of ['prepare',''])result.startingRun.push(await startingRun(client,path));}
 if(!only||only==='progress')result.progress=await progress();
 if(!only||only==='panel-state')result.panelState=await panelState();
 if(!only||only==='waiting-log')result.waitingLog=await waitingLog();
 if(!only||only==='waiting-pace')result.waitingPace=await waitingPace();
 if(!only||only==='liveness')result.liveness=await liveness(client);
 if(only==='run-header')result.runHeader=await runHeader(client);
 if(!only||only==='containers')result.containers=await containersFit(client);
 if(!only||only==='run-rows')result.runRows=await runRows(client);
 if(!only)result.behavior=await behavior(client);
 if(!only){step('selected workflow views');result.selectedWorkflow=await selectedWorkflow(client);}
 if(!process.argv.includes('--behavior-only')&&!only){step('effective settings');result.settings=await statusSettings(client);step('compact run header');result.runHeader=await runHeader(client);step('parallel step groups');result.parallel=await parallel(client);step('browser captures and assertions');result.captures=await captures(client);step('repository strips');result.repositories=await repositories(client);}
 if(!only)result.upstreams=await upstreams(client);
 client.checkFatal();
 await client.close();
 if(!process.argv.includes('--behavior-only')&&!only){step('busy server');result.busy=await busy();}
 await writeFile(client.artifacts+'/checks.json',JSON.stringify(result,null,2)+'\n');
 console.log('UI browser assertions passed. Artifacts: '+client.artifacts);
} catch(error){console.error('ui-browser: FAIL ('+error.message+')');process.exitCode=1;}
finally{try{await client?.close();}catch(error){console.error('ui-browser: FAIL ('+error.message+')');process.exitCode=1;}}
