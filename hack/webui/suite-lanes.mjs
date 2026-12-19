import assert from 'node:assert/strict';

// Execution-node seconds; unmeasured lanes retain weight 1 per invocation.
export const browserLanes = [
 {name:'designPass', seconds:1, calls:1},
 {name:'agentsList', seconds:1, calls:1},
 {name:'agentsListStatus', seconds:1, calls:1},
 {name:'assistedSteps', seconds:20.46, calls:1},
 {name:'behavior', seconds:30.2, calls:1},
 {name:'busy', seconds:10.55, calls:1, fullOnly:true},
 {name:'busyThreadPool', seconds:0.06, calls:1},
 {name:'captures', seconds:9.06, calls:1, fullOnly:true},
 {name:'eventReads', seconds:11.84, calls:1},
 {name:'heldLog', seconds:23.91, calls:1},
 {name:'holdRelease', seconds:24.59, calls:1},
 {name:'holdStats', seconds:16.11, calls:1},
 {name:'initialTimeout', seconds:3, calls:1},
 {name:'issuePriority', seconds:1, calls:1},
 {name:'issueAll', seconds:1, calls:1},
 {name:'issueFollowup', seconds:14.07, calls:1},
 {name:'issueLease', seconds:80.71, calls:1},
 {name:'issueProgress', seconds:1, calls:1},
 {name:'issueR2', seconds:5.38, calls:1},
 {name:'issueRefresh', seconds:7.84, calls:1},
 {name:'issueTabs', seconds:103.39, calls:1},
 {name:'issueViews', seconds:15.37, calls:1},
 {name:'issuesFollowup', seconds:6.57, calls:1},
 {name:'listRows', seconds:105.86, calls:1},
 {name:'liveEvents', seconds:9.38, calls:1},
 {name:'liveness', seconds:23.3, calls:1},
 {name:'logHandoff', seconds:1, calls:1},
 {name:'logPane', seconds:1, calls:1},
 {name:'milestonePicker', seconds:1, calls:1},
 {name:'milestoneSegments', seconds:7.05, calls:1},
 {name:'milestoneView', seconds:1, calls:1},
 {name:'narrowViewport', seconds:73.83, calls:1},
 {name:'noticeHold', seconds:1, calls:1},
 {name:'oneLineRows', seconds:50.6, calls:1},
 {name:'pagesDesign', seconds:43.07, calls:1},
 {name:'panelState', seconds:5.65, calls:1},
 {name:'parallel', seconds:1, calls:1, fullOnly:true},
 {name:'polish', seconds:11.98, calls:1},
 {name:'progress', seconds:1, calls:1},
 {name:'relativeTimes', seconds:1, calls:1},
 {name:'repositories', seconds:1, calls:1, fullOnly:true},
 {name:'ruleChecks', seconds:39.04, calls:1},
 {name:'runDesignA', seconds:19.15, calls:1},
 {name:'runHeader', seconds:1, calls:1, fullOnly:true},
 {name:'runMessages', seconds:1, calls:1},
 {name:'runReasons', seconds:8.0, calls:1},
 {name:'runReview', seconds:13.15, calls:1},
 {name:'runRows', seconds:15.74, calls:1},
 {name:'repoPick', seconds:1.64, calls:1},
 {name:'runViews', seconds:23.66, calls:1},
 {name:'selectedWorkflow', seconds:1, calls:1},
 {name:'sharedTabs', seconds:60.91, calls:1},
 {name:'stableHeader', seconds:1, calls:1},
 {name:'startingRun', seconds:1, calls:2},
 {name:'statusPills', seconds:7.21, calls:1},
 {name:'statusSettings', seconds:8.13, calls:1, fullOnly:true},
 {name:'uiNits', seconds:1, calls:1},
 {name:'upgrade', seconds:1, calls:1},
 {name:'upstreams', seconds:10.54, calls:1},
 {name:'vendorGlyphs', seconds:25.45, calls:1},
 {name:'waitingLog', seconds:1, calls:1},
 {name:'waitingPace', seconds:16.5, calls:1},
];

export function browserLanePlan(lanes=browserLanes) {
 const names=lanes.map(lane=>lane.name);
 assert.equal(new Set(names).size,names.length,'duplicate browser lane registration');
 assert.ok(lanes.every(lane=>/^[A-Za-z]\w*$/.test(lane.name)&&Number.isFinite(lane.seconds)&&lane.seconds>0&&Number.isInteger(lane.calls)&&lane.calls>0),'invalid browser lane registration');
 const halves=[[],[]],loads=[0,0];
 for(const lane of [...lanes].sort((a,b)=>b.seconds*b.calls-a.seconds*a.calls||a.name.localeCompare(b.name))) {
  const index=loads[0]<=loads[1]?0:1;
  halves[index].push(lane.name);loads[index]+=lane.seconds*lane.calls;
 }
 assertBrowserPartition(halves,lanes);
 return halves.map(names=>names.sort());
}

export function assertBrowserPartition(halves,lanes=browserLanes) {
 assert.equal(halves.length,2,'browser requires two UI halves');
 const actual=halves.flat(),expected=lanes.map(lane=>lane.name);
 assert.equal(actual.length,new Set(actual).size,'browser lane appears in both halves');
 assert.deepEqual([...actual].sort(),expected.sort(),'browser halves must cover every registered lane');
}

export function browserLaneSelection(args) {
 const parts=args.filter(arg=>arg.startsWith('--shard='));
 if(!parts.length)return null;
 assert.ok(parts.length===1&&/^--shard=[01]$/.test(parts[0]),'browser shard must be 0 or 1');
 assert.ok(!args.some(arg=>arg.startsWith('--only=')||arg==='--behavior-only'),'browser shard requires its complete lane inventory');
 const index=Number(parts[0].slice(8)),halves=browserLanePlan();
 return {index,names:new Set(halves[index]),all:new Set(browserLanes.map(lane=>lane.name))};
}

export function assertBrowserLaneCoverage(timings,selection,behaviorOnly=false) {
 const expected=browserLanes.filter(lane=>selection?selection.names.has(lane.name):!behaviorOnly||!lane.fullOnly)
  .flatMap(lane=>Array(lane.calls).fill(lane.name)).sort();
 assert.deepEqual(Array.from(timings,row=>row.name).sort(),expected,'browser lane execution must match its complete inventory');
}
