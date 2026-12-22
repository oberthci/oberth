import {writeFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';
import {check,launch} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

const runId = 'e'.repeat(32);
const scenarios = ['fresh', 'outage', 'estimate', 'estimate-passed', 'held-again', 'ended'];
const widths = [390, 1280, 1480];
const fixture = `
const fixedAt = Date.parse('2026-12-20T19:02:04Z');
let holdNowAt = fixedAt, holdCase = 'estimate';
Date.now = () => holdNowAt;
const at = time => '2026-12-20T' + time + 'Z';
const sources = fetch;
const base = {step:'package', node_id:'package-1', pod_uid:'package-pod-1', pod_name:'package-pod', hold_generation:1,
 held_since:at('18:52:13'), end:at('19:22:45'), actionable:true, remaining_seconds:1241, clock_reason:'assist window'};
const first = {actor:'dispatch',label:'dispatcher',told_at:at('18:52:17')};
const repair = {actor:'repair',label:'repair-helper',working:true,expected_at:at('19:07:19'),
 actions:{claimed:at('18:52:19'),exec:at('18:52:33')}};
const people = [first, repair];
function holdPage() {
 if (holdCase === 'fresh') return {holds:[base]};
 if (holdCase === 'outage') return {holds:[{...base,offered_at:at('19:01:13'),end:at('19:06:13'),
  remaining_seconds:249,clock_reason:'notice window'}]};
 if (holdCase === 'ended') return {holds:[], hold_ends:[{...base, end:undefined, at:at('19:01:10'), outcome:'released',
  participants:[first,{...repair,actions:{...repair.actions,patched:at('19:00:20')}}]}]};
 if (holdCase === 'held-again') return {holds:[{...base,hold_generation:2,held_since:at('18:59:28'),end:at('19:29:28'),
  participants:[{...repair,told_at:null,expected_at:at('19:14:51'),actions:{claimed:at('18:59:51')}}]}],
  hold_ends:[{...base,end:undefined,at:at('18:58:31'),outcome:'resumed, failed',participants:[]}]};
 if (holdCase === 'fold') return {holds:[{...base,participants:[...people,
  ...Array.from({length:7},(_,i)=>({actor:'reader-'+i,label:'review-helper-with-a-long-label-'+i,actions:{looked:at('18:53:0'+i)}})),
  {actor:'reader-0',label:'review-helper-with-a-long-label-0',actions:{looked:at('18:54:01')}}]}]};
 return {holds:[{...base,participants:people}]};
}
window.fetch = async (path,options) => {
 const url = new URL(path,location.href);
 if (url.pathname === '/mcp' && JSON.parse(options.body).params.name === 'run_hold_list')
  return Response.json({result:{structuredContent:holdPage()}});
 if (['/api/runs/${runId}/logs','/api/runs/${runId}/containerlog'].includes(url.pathname))
  return Response.json({content:'$ go test ./...\\nPreparing package checks\\n--- FAIL: TestPackageManifest\\n    manifest_test.go:42: package index did not match the manifest\\nFAIL\\n',meta:{follow:false}});
 const response = await sources(path,options);
 if (url.pathname !== '/api/runs/${runId}') return response;
 const run = await response.json();
 const ended = holdCase === 'ended';
 const names = ['prepare-base','compile','unit','package','publish'];
 const steps = names.map((name,i)=>({name,plan_path:name,status:i<3?'passed':i===3?(ended?'failed':'held'):'pending',
  started_at:i===3?at('18:46:17'):i<3?at('18:40:00'):null,finished_at:i<3?at('18:46:17'):null,
  attempt_count:i<4?1:0,attempts:i<4?[{node_id:name+'-1',pod_name:name+'-pod'}]:[],
  display_reason:i===3?(ended?'hold released':'held for a fix'):'',logs:i<4?[{node_id:name+'-1',pod_name:name+'-pod',container:'main'}]:[]}));
 return Response.json({...run,repo:'origin/team/widget',ref:'refs/heads/fix/package-index',steps,
  held:!ended,status:ended?'failed':'running',display_reason:ended?'hold released':'held for a fix',
  started_at:at('18:40:00'),finished_at:ended?at('19:01:10'):null,started:true,passed:3,failed:+ended,
  running:+!ended,step_count:5,steps_planned_exact:true,steps_running:1,next:null,next_display:'',issues:[]});
};
`;

async function render(client, scenario, width, palette) {
 await client.cdp('Emulation.setDeviceMetricsOverride', {width,height:820,deviceScaleFactor:1,mobile:false});
 await client.evaluate(`(async()=>{
  holdCase=${JSON.stringify(scenario)};holdNowAt=holdCase==='estimate-passed'?Date.parse(at('19:09:25')):fixedAt;
  theme(${JSON.stringify(palette)});await route();await document.fonts.ready;
 })()`);
 await classicScrollbar(client,17);
 await client.evaluate(`new Promise(resolve=>{
  const ready=()=>document.querySelector('.terminal pre')?.textContent.includes('TestPackageManifest')?resolve():requestAnimationFrame(ready);
  ready();
 })`);
}

export async function noticeHold(firstShot = false) {
 const client = await launch({env:{OBERTH_UI_HOLD_RELEASE:'1',OBERTH_UI_HOLD_PHASE:'notice'},
  artifacts:process.env.OBERTH_UI_ARTIFACTS+'/hold-timeline'});
 try {
  await client.cdp('Emulation.setTimezoneOverride',{timezoneId:'UTC'});
  await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:fixture});
  await client.loaded('/runs/'+runId,'.hold-timeline');
  if (firstShot) {
   await render(client,'estimate',1280,'light');
   const shot = await client.cdp('Page.captureScreenshot',{format:'png'});
   const path = client.artifacts+'/estimate-light-1280.png';
   await writeFile(path,Buffer.from(shot.data,'base64'));
   console.log(path);
   return;
  }
  for (const scenario of scenarios) for (const palette of ['light','dark']) for (const width of widths) {
   await render(client,scenario,width,palette);
   const facts = await client.evaluate(`(()=>{
    const list=document.querySelector('.hold-timeline'), rows=[...list.children];
    const read=node=>{const style=getComputedStyle(node),range=document.createRange();range.selectNodeContents(node);
     return {one:style.whiteSpace==='nowrap'&&new Set([...range.getClientRects()].map(rect=>rect.top)).size===1,ellipsis:style.textOverflow==='ellipsis',
      title:node.title,text:node.textContent,clipped:node.scrollWidth>node.clientWidth};};
    return {rows:rows.map(row=>({at:row.querySelector('.hold-time').textContent,
     timeFits:row.querySelector('.hold-time').scrollWidth<=row.querySelector('.hold-time').clientWidth,
     label:read(row.querySelector('.hold-event-text')),now:row.getAttribute('aria-current')==='time'})),
     remedy:document.querySelector('.with-hold-timeline .step-next')?.textContent,
     remedyCut:[...document.querySelectorAll('.with-hold-timeline .step-next')].some(node=>node.scrollWidth>node.clientWidth),
     days:rows.every(row=>row.querySelector('.hold-time').title.includes('2026')),
     status:document.querySelector('.hold-duration-facts')?.innerText,
     heldTimeVisible:document.querySelector('.hold-duration-facts')?.checkVisibility(),
     overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(!facts.remedyCut&&facts.days,'the go-on sentence must be whole and every time must tell its day '+JSON.stringify({scenario,width,facts}));
   const rows = facts.rows, nowIndex = rows.findIndex(row=>row.now), last = rows.at(-1);
   check(!facts.overflow&&rows.length<=8&&rows.every(row=>row.timeFits&&row.label.one&&row.label.ellipsis&&
    row.label.text===row.label.title),'timeline rows must fit '+JSON.stringify({scenario,palette,width,facts}));
   check(rows[0].at==='18:46:17'&&rows[1].at==='18:52:13','start and failure clocks moved');
   check(scenario==='ended' ? nowIndex===-1&&last.label.text==='hold released'&&!facts.remedy :
    nowIndex>=0&&facts.remedy.includes('or resume from here')&&/^\d{2}:\d{2}$/.test(last.at)&&
    last.label.text==='closes by itself if nobody goes on','hold end or remedy lost '+scenario);
   if (scenario==='outage') check(rows.some(row=>row.at==='19:01:13'&&row.label.text==='first offered for repair')&&last.at==='19:06','first-offer clock or full notice missing after outage');
   if (scenario==='estimate') check(facts.heldTimeVisible&&facts.status==='ran 5m 56s · held 9m 51s'&&rows[nowIndex+1].at==='19:07'&&rows[nowIndex+1].label.text==='done, as estimated by repair-helper','upcoming estimate misplaced');
   if (scenario==='estimate-passed') check(rows[nowIndex-1].at==='19:07:19'&&rows[nowIndex-1].label.text==='estimated end passed','elapsed estimate misplaced');
   if (scenario==='held-again') check(facts.status==='ran 6m 53s · held 2m 36s'&&rows.some(row=>row.label.text==='resumed')&&!rows.some(row=>row.label.text.includes('and failed')),'second hold uses first failure '+JSON.stringify(facts));
   const shot = await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/${scenario}-${palette}-${width}.png`,Buffer.from(shot.data,'base64'));
  }
  await render(client,'fold',390,'light');
  const fold = await client.evaluate(`(()=>{
   const list=document.querySelector('.hold-timeline'), details=list.querySelector('details'), summary=details.querySelector('summary');
   const before=list.querySelectorAll(':scope > li').length;
   const hidden=[...details.querySelectorAll('.hold-event-text')];
   summary.click();
   return {before,open:details.open,text:summary.textContent,inner:hidden.length,shown:hidden.every(row=>row.checkVisibility()),
    clipped:hidden.some(row=>row.scrollWidth>row.clientWidth&&row.title===row.textContent),
    duplicate:[...list.querySelectorAll('.hold-event-text')].filter(row=>row.textContent==='review-helper-with-a-long-label-0 looked').length};
  })()`);
  check(fold.before===8&&fold.open&&fold.shown&&fold.clipped&&fold.duplicate===1&&fold.text===fold.inner+' more',
   'fold failed to preserve readable rows '+JSON.stringify(fold));
  await render(client,'estimate',1280,'light');
  const clock = await client.evaluate(`(()=>{
   const list=document.querySelector('.hold-timeline'), current=list.querySelector('[aria-current=time]');
   const time=()=>current.firstElementChild.textContent, before=time(), entries=[...list.children];
   holdNowAt+=30000;
   Object.defineProperty(document,'hidden',{value:true,configurable:true});
   refreshTimes();const hidden=time();
   delete document.hidden;refreshTimes();
   return {before,hidden,visible:time(),siblings:entries.every((row,i)=>row===list.children[i])};
  })()`);
  check(clock.before==='19:02:04'&&clock.hidden===clock.before&&clock.visible==='19:02:34'&&clock.siblings,
   'existing clock must update only the visible now row '+JSON.stringify(clock));
  const second = await client.evaluate(`new Promise(resolve=>{
   const list=document.querySelector('.hold-timeline'), row=list.querySelector('[aria-current=time]'), held=document.querySelector('.hold-duration-facts');
   const changed=[], watch=new MutationObserver(all=>all.forEach(item=>changed.push(item.target)));
   watch.observe(document.querySelector('main'),{childList:true,subtree:true,characterData:true});
   const before=[row.textContent,held.textContent];holdNowAt+=1000;
   setTimeout(()=>{watch.disconnect();resolve({before,after:[row.textContent,held.textContent],
    others:changed.filter(node=>!row.contains(node)&&!held.contains(node)).map(node=>node.className||node.nodeName)});},1500);
  })`);
  check(second.before[0]!==second.after[0]&&second.before[1]!==second.after[1]&&!second.others.length,
   'now and the held time must move each second and change nothing else '+JSON.stringify(second));
  return {scenarios,widths,fold,clock,second};
 } finally {await client.close();}
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href)
 await noticeHold(process.argv.includes('--first-shot'));
