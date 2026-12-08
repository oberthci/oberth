import {writeFile} from 'node:fs/promises';
import {check, step, deadline} from './cdp.mjs';
import {workspaceFixture, workspaceInjection} from './workspace-fixture.mjs';

export async function milestonePicker(client) {
 const fixture = workspaceFixture(), updated_at = '2026-11-16T20:20:00Z';
 fixture.milestones = [{id:7,title:'Completed release',state:'closed',kind:'milestone',updated_at},
  {id:8,title:'Next release',state:'open',kind:'milestone',updated_at,counts:{open:1,closed:0}}];
 fixture.issues = fixture.issues.slice(0,3).map((issue,i)=>({...issue,milestone:i<2?7:8,state:i<2?'closed':'open'}));
 fixture.counts = {open:1,closed:2}; fixture.unassigned = {open:0,closed:0};
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:`window.alert=()=>{};window.confirm=()=>true;window.prompt=()=>null;`+workspaceInjection(fixture)});
 const results = [];
 const metrics = () => client.evaluate(`(() => {
  const picker=document.querySelector('.milestone-picker');
  return {visible:picker.checkVisibility(),value:picker.value,text:picker.selectedOptions[0]?.textContent,
   search:location.search,heading:document.querySelector('.workspace-top h1').textContent,
   rows:document.querySelectorAll('.issues a.row').length,
   closedOption:[...picker.options].some(option=>new URL(option.value,location.href).searchParams.get('milestone')==='7'),
   closedSidebar:Boolean(document.querySelector('.milestone-row[href*="milestone=7"]'))};
 })()`);
 const reload = source => deadline('refresh milestone picker', () => client.evaluate(`new Promise(resolve=>{
  const old=document.querySelector('.milestones').firstChild;
  const observer=new MutationObserver(()=>{if(document.querySelector('.milestones').firstChild!==old){observer.disconnect();resolve();}});
  observer.observe(document.querySelector('main'),{subtree:true,childList:true});
  ${source}
  [...document.querySelectorAll('button')].find(button=>button.textContent==='Reload').click();
 })`));
 const selected = async (width, phase) => {
  const state = await metrics();
  check(state.visible && state.text==='Completed release' && new URL(state.value,'http://example.test').searchParams.get('milestone')==='7', 'selected closed milestone falsely displays another filter in mobile picker');
  check(new URLSearchParams(state.search).get('milestone')==='7' && state.heading==='Completed release' && state.rows===2, 'selected closed milestone view changed');
  results.push({width,phase,...state});
 };
 try {
  for (const width of [430,320]) {
   step('mobile milestone picker at '+width);
   await client.cdp('Emulation.setDeviceMetricsOverride', {width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?milestone=7&state=closed','.milestone-row');
   await selected(width,'direct');
   await reload(`workspaceData.milestones[0].state='open';workspaceData.milestones[0].counts={open:0,closed:2};`);
   check((await metrics()).text==='Completed release', 'open milestone picker selection changed');
   await reload(`workspaceData.milestones[0].state='closed';delete workspaceData.milestones[0].counts;`);
   await selected(width,'closed on reload');
   const capture = await client.cdp('Page.captureScreenshot', {format:'png'});
   await writeFile(client.artifacts+'/MSVIEW-picker-'+width+'.png',Buffer.from(capture.data,'base64'));
   await deadline('choose All open issues from mobile picker', () => client.evaluate(`new Promise(resolve=>{
    const observer=new MutationObserver(()=>{if(document.querySelector('.workspace-top h1').textContent==='Issues'){observer.disconnect();resolve();}});
    observer.observe(document.querySelector('main'),{subtree:true,childList:true});
    const picker=document.querySelector('.milestone-picker');picker.selectedIndex=0;picker.dispatchEvent(new Event('change',{bubbles:true}));
   })`));
   const all = await metrics(), query = new URLSearchParams(all.search);
   check(all.text==='All open issues' && !query.has('milestone') && !query.has('state') && all.rows===1 && !all.closedOption, 'mobile picker cannot return to All open issues');
   results.push({width,phase:'all open',...all});
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride', {width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 return results;
}
