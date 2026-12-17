import {writeFile} from 'node:fs/promises';
import {check,step,deadline} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function milestonePicker(client) {
 step('selected closed milestone on mobile');
 const fixture=workspaceFixture();fixture.milestones=[{id:7,title:'Completed release',state:'closed',kind:'milestone'},{id:8,title:'Next release',state:'open',kind:'milestone',counts:{open:1,closed:0}}];
 fixture.issues=fixture.issues.slice(0,3).map((i,k)=>({...i,milestone:k<2?7:8,state:k<2?'closed':'open'}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  for(const width of [400,320]){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});await client.loaded('/issues?milestone=7&view=closed&milestone_state=closed','.lens-tabs [aria-current="page"]');
   const state=await client.evaluate(`({visible:document.querySelector('.milestone-picker').checkVisibility(),text:document.querySelector('.milestone-picker').selectedOptions[0]?.textContent,rows:document.querySelectorAll('.issues a.row').length,sidebar:!!document.querySelector('.ms-row:not(.priority-row)[href*="milestone=7"]')})`);
   check(state.visible&&state.text==='Completed release 2/2'&&state.rows===2&&state.sidebar,'closed picker selection changed '+JSON.stringify(state));results.push({width,...state});
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/milestone-picker-'+width+'.png',Buffer.from(shot.data,'base64'));
   await client.evaluate(`const p=document.querySelector('.milestone-picker');p.selectedIndex=0;p.dispatchEvent(new Event('change',{bubbles:true}));`);
   await deadline('clear milestone picker',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!new URLSearchParams(location.search).has('milestone')&&document.querySelector('.milestone-picker')?.selectedOptions[0]?.textContent==='All milestones'){observer.disconnect();resolve();}};const observer=new MutationObserver(test);observer.observe(document,{subtree:true,childList:true});test();})`));
   check(await client.evaluate(`!!document.querySelector('.milestone-picker option[value*="milestone=7"]')&&new URLSearchParams(location.search).get('view')==='closed'&&new URLSearchParams(location.search).get('milestone_state')==='closed'`),'clearing picker changed view or hid the closed milestone');
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}
