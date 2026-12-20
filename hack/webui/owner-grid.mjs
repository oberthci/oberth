import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection,fixtureIssueCounts} from './workspace-fixture.mjs';

// Port of the approved prototype's guide overlay: compare every side row edge
// within the main panel's height against the main row edges, within one pixel.
export async function ownerGrid(client) {
 const fixture=workspaceFixture(),wideCounts=fixtureIssueCounts([...Array.from({length:26},()=>({state:'open'})),...Array.from({length:2000},()=>({state:'closed'}))]);
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
const gridFetch=fetch;window.ownerGridReads=[];fetch=async(path,options)=>{
 const url=new URL(path,location.href);if(url.pathname.startsWith("/api/")&&url.pathname!=="/api/events/wait")ownerGridReads.push(url.pathname);
 const response=await gridFetch(path,options);
 if(url.pathname!=="/api/issues")return response;
 const page=await response.json();page.workspace.milestones[0].counts=${JSON.stringify(wideCounts)};
 return new Response(JSON.stringify(page));
};`}),results=[];
 try {
  for(const width of [1440,1100,400])for(const palette of ['dark','light'])for(const [path,selector] of [['/runs?view=all','.runs a.row'],['/repos?view=all','.repos a.row'],['/issues?view=closed','.issues a.row']]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.loaded(path,selector);await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const initialReads=await client.evaluate('ownerGridReads.length');
   if(path.startsWith('/repos'))await client.evaluate(`(async()=>{const original=fetch;window.fetch=async(path,options)=>{const response=await original(path,options);if(new URL(path,location.href).pathname!=='/api/repos')return response;const page=await response.json();page.repositories.forEach((repo,i)=>{if(repo.latest_run)repo.latest_run.created_at=i%2?'2026-11-16T15:00:00Z':'2026-11-15T15:00:00Z';});return new Response(JSON.stringify(page));};try{await screen.reading;await screen.read();}finally{window.fetch=original;}})()`);
   const metrics=await client.evaluate(`(()=>{
    const layout=main.querySelector('.workspace'),panel=layout.querySelector('.list-panel'),side=layout.querySelector('aside'),top=layout.getBoundingClientRect().top;
    const visible=n=>Boolean(n?.checkVisibility()),edges=el=>[...(el?.querySelectorAll('.lens-tabs,.row')||[])].filter(visible).map(n=>n.getBoundingClientRect().bottom-top);
    const mainEdges=edges(panel),sideEdges=edges(side),last=Math.max(...mainEdges),shared=sideEdges.filter(y=>y<=last+1),off=shared.filter(y=>!mainEdges.some(z=>Math.abs(z-y)<=1));
    const panels=[panel,side].filter(visible),overflow=panels.flatMap(p=>[...p.querySelectorAll('.row > *')].filter(visible).map(n=>{const r=n.getBoundingClientRect(),b=p.getBoundingClientRect();return {text:n.textContent,left:r.left,right:r.right,panelLeft:b.left,panelRight:b.right,scroll:n.scrollWidth,client:n.clientWidth,clipped:getComputedStyle(n).overflowX==="hidden"};})).filter(c=>c.left<c.panelLeft-.5||c.right>c.panelRight+.5||!c.clipped&&c.scroll>c.client+1);
    const when=[...panel.querySelectorAll('.repo-when')].filter(visible).map(n=>{const b=n.getBoundingClientRect();return {left:b.left,right:b.right,title:n.title,text:n.textContent};});
    return {sideVisible:visible(side),mainEdges,sideEdges,off,overflow,when,pageWidth:document.documentElement.scrollWidth,heads:side?.querySelectorAll('.row.head').length||0,fractions:[...(side?.querySelectorAll('.ms-fraction')||[])].map(n=>n.textContent),rows:[...layout.querySelectorAll('.row')].filter(visible).map(n=>({text:n.textContent,height:n.getBoundingClientRect().height,head:n.classList.contains('head'),bar:n.classList.contains('ms-title')}))};
   })()`);
   check(path.startsWith('/repos')?!metrics.sideVisible:width<1100||metrics.sideVisible,'side panel hidden at desktop '+JSON.stringify({width,path,metrics}));
   check(width<1100||!metrics.off.length,'side row edges miss the main grid '+JSON.stringify({width,path,metrics}));
   if(path.startsWith('/issues')&&width>=1100)check(metrics.fractions.includes('2000/2026'),'widest milestone progress fixture missing');
   check(path.startsWith('/runs')?width<1100||metrics.heads===1:metrics.heads===0,'side panel needs one column header');
   check(!metrics.overflow.length&&metrics.pageWidth<=width,'cell content leaves its panel '+JSON.stringify({width,path,metrics}));
   check(metrics.rows.every(r=>r.height===(r.head?38:r.bar?44:37)),'shared fixed row heights missing '+JSON.stringify({width,path,metrics}));
   if(path.startsWith('/repos')&&width>=1100)check(metrics.when.length===4&&metrics.when.every(r=>r.title&&Math.abs(r.left-metrics.when[0].left)<=1&&Math.abs(r.right-metrics.when[0].right)<=1),'When column edges differ '+JSON.stringify(metrics.when));
   if(path.startsWith('/repos')&&width>=1100)check(metrics.when.filter(r=>r.text!=='—'&&r.text!=='When').every(r=>/^(just now|\d+m ago|\d+h \d+m ago|\d+d ago|\d{4}-\d{2}-\d{2})$/.test(r.text)&&/ GMT[+-]\d{4}/.test(r.title)),'When must use the shared relative age and viewer-local hover '+JSON.stringify(metrics.when));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/grid-${path.split('?')[0].slice(1)}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   const reads=initialReads;
   await client.loaded(path,selector);await client.evaluate('screen.reading');
   const refreshed=await client.evaluate('ownerGridReads.length');check(refreshed===reads,'grid refresh changed read count '+JSON.stringify({path,width,reads,refreshed}));
   results.push({width,palette,path,reads,refreshed,...metrics});
  }
  return results;
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}
