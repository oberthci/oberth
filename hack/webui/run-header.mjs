import {writeFile} from 'node:fs/promises';
import {headerNits} from './run-header-nits.mjs';
import {metadata} from './run-header-metadata.mjs';
import {headerActions} from './run-header-actions.mjs';
import {wideCounts} from './run-header-wide.mjs';
import {stepReasons} from './step-reasons.mjs';
import {check} from './cdp.mjs';

export async function runHeader(client) {
 const results=[];
 for(const width of [1024,760,400,360]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/33333333','.steps a.row');
  await client.evaluate(`(async()=>{screen.controller.abort();window.headerRun=await get('/api/runs/33333333');window.headerRuns=await Promise.all(['a','b'].flatMap(prefix=>[0,1,2,3,4].map(index=>get('/api/runs/'+prefix+index.toString(16).padStart(30,'0')+'0'))));})()`);
  for(const theme of ['light','dark','mono','color'])for(const [index,status] of ['queued','running','passed','failed','cancelled'].entries())for(const specific of [false,true]) {
   const metrics=await client.evaluate(`(async()=>{
    document.documentElement.dataset.theme=${JSON.stringify(theme)};
    const run={...headerRuns[${index+(specific?5:0)}],status:${JSON.stringify(status)},step_count:14,passed:13,failed:0,pending:0,steps_planned_exact:true};
    if(run.status==='queued'){run.started_at=null;run.commit_sha=null;run.pending=14;run.passed=0;}
    if(run.status==='failed'){run.passed=12;run.failed=1;run.pending=1;}
    const header=document.querySelector('.run-head'),actions=runActions(screen,run,[],[]);
    header.replaceChildren(...runHeader(run,actions,false));
    fitRunHeader(header.firstElementChild);
    const rect=header.getBoundingClientRect(),style=getComputedStyle(header),summary=header.querySelector('.run-summary'),meta=header.querySelector('.run-meta');
    const line=node=>{const range=document.createRange();range.selectNodeContents(node);return range.getBoundingClientRect().height;};
    return {height:rect.height-parseFloat(style.paddingTop)-parseFloat(style.paddingBottom)-parseFloat(style.borderTopWidth)-parseFloat(style.borderBottomWidth),lineHeight:parseFloat(style.lineHeight),summary:summary.textContent,counts:header.querySelector('.run-counts').textContent,
     reason:header.querySelector('.run-reason .summary-text')?.textContent||'',reasonHeight:header.querySelector('.run-reason .summary-text')?line(header.querySelector('.run-reason .summary-text')):0,
     wrapped:header.querySelector('.run-counts').getBoundingClientRect().top>=summary.querySelector('h1').getBoundingClientRect().bottom-.5,summaryHeight:summary.getBoundingClientRect().height,metaHeight:meta.getBoundingClientRect().height,
     duration:summary.querySelector('.duration')?.textContent,queuedGap:header.querySelector('.run-counts').getBoundingClientRect().left-summary.querySelector('h1').getBoundingClientRect().right,gap:parseFloat(getComputedStyle(summary).columnGap),
     sizes:[summary,meta,...summary.children].map(node=>[node.className,node.clientWidth,node.scrollWidth,getComputedStyle(node).fontSize]),overflow:document.documentElement.scrollWidth>innerWidth||summary.scrollWidth>summary.clientWidth||meta.scrollWidth>meta.clientWidth,
     cancel:Array.from(summary.querySelectorAll('button')).map(node=>({text:node.textContent,disabled:node.disabled,right:node.getBoundingClientRect().right})),right:rect.right};
   })()`);
   check(metrics.summary.startsWith(status)&&!metrics.summary.includes('run is'),'status sentence retained '+JSON.stringify(metrics));
   const metaLines=width<760?2:1;
   check(!metrics.overflow&&metrics.summaryHeight<=metrics.lineHeight*(metrics.wrapped?2:1)&&metrics.metaHeight<=metrics.lineHeight*metaLines&&metrics.height<=metrics.lineHeight*(2+metaLines+Number(metrics.wrapped)),'header exceeds its wrapped layout or overflows '+JSON.stringify({width,theme,status,...metrics}));
   check(metrics.reason===(specific&&status!=='passed'?'waiting for a node':'')&&metrics.reasonHeight<=metrics.lineHeight&&(!metrics.reason||metrics.reason==='waiting for a node'),'reason cut or missing '+JSON.stringify(metrics));
   check(metrics.counts===(status==='queued'?'0/14 passed · 14 pending':status==='failed'?'12/14 passed · 1 failed · 1 pending':'13/14 passed'),'step counts changed '+JSON.stringify(metrics));
   if(status==='queued')check(metrics.duration===undefined&&(metrics.wrapped||Math.abs(metrics.queuedGap-metrics.gap)<0.5),'queued header reserves an empty duration gap '+JSON.stringify({width,theme,metrics}));
   check(['queued','running'].includes(status)?metrics.cancel.length===1&&!metrics.cancel[0].disabled&&metrics.cancel[0].right<=metrics.right:metrics.cancel.length===0,'Cancel visibility wrong '+JSON.stringify(metrics));
   const detail=await client.evaluate(`(()=>{const node=document.querySelector('.run-meta details');node.querySelector('summary').click();return {open:node.open,text:node.textContent,height:node.querySelector('pre').getBoundingClientRect().height,link:node.querySelector('a').getBoundingClientRect().height};})()`);
   check(detail.open&&detail.height>0&&(width>=1000||detail.link>0)&&detail.text.includes('Run ID:')&&detail.text.includes('feature/search')&&detail.text.includes('Other runs of this ref'),'Detail lost metadata or does not expand '+JSON.stringify(detail));
   await client.evaluate(`document.querySelector('.run-meta summary').click()`);
   if(!specific&&status==='running'&&((width===1024&&theme==='light')||(width===400&&theme==='dark'))) {
    const height=await client.evaluate(`Math.ceil(document.querySelector('.run-head').getBoundingClientRect().bottom)`);
    const shot=await client.cdp('Page.captureScreenshot',{format:'png',clip:{x:0,y:0,width,height,scale:1}});
    await writeFile(`${client.artifacts}/run-header-${width}-${theme}.png`,Buffer.from(shot.data,'base64'));
   }
   results.push({width,theme,status,...metrics});
  }
 }
 results.push(...await wideCounts(client));
 results.push(...await metadata(client));
 results.push(...await headerNits(client));
 await headerActions(client);
 results.push(...await stepReasons(client));
 return results;
}
