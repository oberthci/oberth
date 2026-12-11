import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function milestoneSegments(client) {
 await milestoneTones(client);
 step('minimum milestone segment visibility in detail and sidebar');
 const results=[];
 for(const [name,distribution] of [['detail-regression',{landed:99,active:1}],['small-final',{closed:1,released:1,landed:996,review:1,active:1}],['small-leading',{closed:1,released:1,landed:1,review:1,active:996}]]) {
  const fixture=workspaceFixture(),base=fixture.issues[0];
  fixture.issues=Object.entries(distribution).flatMap(([kind,count])=>Array.from({length:count},()=>({...base,state:kind==='closed'?'closed':'open',work_status:['active','review'].includes(kind)?kind:'todo',delivery:['landed','released'].includes(kind)?kind:'none',milestone:102,stale:false,lock:kind==='active'?base.lock:null}))).map((issue,i)=>({...issue,id:2000-i,title:'Milestone work '+i}));
  const counts={open:fixture.issues.filter(i=>i.state==='open').length,closed:0,released:0,landed:0,review:0,active:0,waiting:0,todo:0,stale:0,...distribution};
  fixture.counts=counts;fixture.unassigned={};fixture.milestones=[{id:102,title:'G1',state:'open',kind:'milestone',counts}];
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
  try {
   for(const width of [1440,1100,400])for(const palette of ['dark','light'])for(const detail of [true,false]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    await client.loaded(detail?'/issues/2000?tab=description':'/issues?view=all&milestone=102',detail?'.issue-fields':'.issue-group');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const state=await client.evaluate(`(()=>{const bars=[...document.querySelectorAll('.milestone-bar,.done-bar')].filter(n=>n.checkVisibility()&&n.children.length).map(bar=>{const b=bar.getBoundingClientRect();return {context:bar.closest('.issue-fields')?'detail':bar.closest('.milestones')?'sidebar':'group',width:b.width,segments:[...bar.children].map(n=>{const r=n.getBoundingClientRect();return {name:n.className,width:r.width,visible:Math.max(0,Math.min(r.right,b.right)-Math.max(r.left,b.left))};})};});return {bars,overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issue-fields .row,.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().height)};})()`);
    results.push({name,width,palette,detail,...state});
    check(state.bars.length===(detail?1:width>=1100?1:0),'milestone segment caller coverage '+JSON.stringify(results.at(-1)));
    for(const bar of state.bars) {
     check(bar.segments.length===new Set(Object.keys(distribution).map(k=>({landed:'merged',released:'merged',active:'working'}[k]||k))).size,'nonzero milestone segment missing');
     check(bar.segments.every(s=>s.width>=2-1/64&&s.visible>=s.width-1/64),'nonzero milestone segment clipped or below minimum '+JSON.stringify(results.at(-1)));
    }
    check(!state.overflow&&state.rows.every(h=>h===37),'minimum milestone segments wrap rows '+JSON.stringify(results.at(-1)));
    if(name==='detail-regression'&&detail){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/detail-segments-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));}
   }
  }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 await writeFile(client.artifacts+'/milestone-segments.json',JSON.stringify(results,null,2)+'\n');
 return results;
}

async function milestoneTones(client) {
 const fixture=workspaceFixture();fixture.issues[0].work_status='waiting';fixture.issues[0].lock=null;fixture.issues[11].milestone=102;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
  for(const palette of ['auto','dark','light','mono','color']) {
   const tones=await client.evaluate(`(()=>{theme(${JSON.stringify(palette)});return ['blocked','idle'].map(view=>({view,bar:getComputedStyle(document.querySelector('.segment-'+view)).backgroundColor,tab:getComputedStyle(document.querySelector('.ltab.'+view+' b')).color}));})()`);
   check(tones.every(t=>t.bar===t.tab),'milestone segment must share its view tab tone '+JSON.stringify({palette,tones}));
   if(palette!=='mono')check(tones[0].bar!==tones[1].bar,'Blocked and Idle need distinct tones '+JSON.stringify({palette,tones}));
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}
