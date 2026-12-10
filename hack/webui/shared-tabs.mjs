import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function sharedTabs(client,{baseline=process.argv.includes('--baseline')}={}) {
 const source=workspaceInjection(workspaceFixture())+`
 const tabCountsFetch=fetch;
 window.fetch=async(path,options)=>{
  const response=await tabCountsFetch(path,options),url=new URL(path,location.href);
  if(url.pathname!=='/api/runs/counts'||url.searchParams.has('held'))return response;
  const counts=await response.json();Object.assign(counts,{queued:0,running:1,failed:0,passed:1166,cancelled:0});
  return new Response(JSON.stringify(counts));
 };`;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source}),results=[];
 try {
  for(const width of [1440,1100,400,320,760,820,1340])for(const palette of ['dark','light','mono','color']) {
   const pages=[];
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   for(const [page,path,label] of [['runs','/runs?view=all','Run views'],['repos','/repos?view=all','Repository views'],['issues','/issues?view=all','Issue views']]) {
    await client.loaded(path,'.lens-tabs');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const geometry=await client.evaluate(`(()=>{
     const strip=document.querySelector('[aria-label=${JSON.stringify(label)}]'),panel=strip.closest('.list-panel'),tabs=[...strip.querySelectorAll('.ltab')],first=tabs[0],r=strip.getBoundingClientRect(),p=panel.getBoundingClientRect(),f=first.getBoundingClientRect(),s=getComputedStyle(first);
     return {label:strip.getAttribute('aria-label'),left:r.left,top:r.top,height:r.height,firstLeft:f.left,panelLeft:p.left,first:first.className,firstText:first.firstChild.textContent,allCount:strip.querySelector('.ltab.all b').textContent,
      scroll:strip.scrollWidth>strip.clientWidth,overflow:document.documentElement.scrollWidth>innerWidth,wrap:getComputedStyle(strip).flexWrap,
      style:{font:s.fontSize,padding:s.paddingInline,gap:s.gap,color:s.color,border:s.borderLeftWidth,active:s.boxShadow},
      counts:tabs.map(n=>n.querySelector('b')?.textContent),whole:tabs.every(n=>{const b=n.getBoundingClientRect();return b.left>=r.left-1&&b.right<=r.right+1&&n.scrollWidth<=n.clientWidth;}),
      rows:[...document.querySelectorAll('.runs a.row,.repos a.row,.issues a.row')].map(n=>({height:n.getBoundingClientRect().height,scroll:n.scrollWidth>n.clientWidth}))};
    })()`);
    if(!baseline){
     check(geometry.first.split(' ').includes('all')&&Math.abs(geometry.firstLeft-geometry.left)<=1&&Math.abs(geometry.left-geometry.panelLeft-1)<=1,'shared tabs must start with All at the left edge '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.height===44&&!geometry.scroll&&!geometry.overflow&&geometry.wrap==='nowrap'&&geometry.whole&&geometry.rows.every(r=>r.height===37&&!r.scroll),'shared tab strip or row overflow '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.counts.every(n=>/^\d+$/.test(n))&&(page!=='runs'||geometry.allCount==='1167'),'shared tab counts must be plain digits '+JSON.stringify(geometry));
    }
    if([1440,1100,400].includes(width)&&['dark','light'].includes(palette)){
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/G-${page}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
    }
    pages.push({page,...geometry});results.push({page,width,palette,...geometry});
   }
   if(!baseline)check(pages.every(p=>Math.abs(p.left-pages[0].left)<=1&&Math.abs(p.top-pages[0].top)<=1&&p.height===pages[0].height&&JSON.stringify(p.style)===JSON.stringify(pages[0].style)),'primary tab strips must share position, height and style '+JSON.stringify({width,palette,pages}));
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}
