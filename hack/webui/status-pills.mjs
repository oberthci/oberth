import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

const cases=[...['queued','running','held','passed','failed','cancelled'].map(status=>({status,display_reason:''})),
 ...['assisted; not evidence','resumed; not evidence','credential withheld: not default branch','credential withheld: default unverified'].map(display_reason=>({status:'passed',display_reason})),
 {status:'failed',display_reason:'assisted; not evidence',repo:'origin/team/'+'long-repository-'.repeat(4),started_at:'2026-11-15T04:58:00Z',finished_at:'2026-11-15T15:00:00Z'}];

export async function statusPills(client) {
 await statusExplanations(client);
 const results=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const pillFetch=fetch;
  window.fetch=async(path,options)=>{
   const response=await pillFetch(path,options);
   if(new URL(path,location.href).pathname!=='/api/runs')return response;
   const page=await response.json();
   page.runs=${JSON.stringify(cases)}.map((item,index)=>({...page.runs[0],...item,id:index.toString(16).padStart(32,'0'),selected_file:'',assist_count:0}));
   return new Response(JSON.stringify(page));
  };`});
 try {
  for(const width of [320,360,400,500,600,760,840,899,900,1024,1280]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for(const theme of ['light','dark','mono','color']) {
    await client.loaded('/runs','.runs a.row');
    await client.evaluate(`theme(${JSON.stringify(theme)})`);
    const runs=await client.evaluate(`(()=>{
     screen.controller.abort();
     const measure=node=>{
      const box=node.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(node);
      return {width:box.width,whole:Array.from(range.getClientRects()).filter(rect=>rect.width).every(rect=>rect.left>=box.left-.5&&rect.right<=box.right+.5)};
     };
     return {overflow:document.documentElement.scrollWidth>innerWidth,rows:Array.from(document.querySelectorAll('.runs a.row')).map(row=>{
      const pill=row.querySelector('.state'),mark=pill.querySelector('.assist-mark'),svg=mark?.querySelector('svg'),path=svg?.querySelector('path');
      return {height:row.getBoundingClientRect().height,columns:row.children.length,overflow:row.scrollWidth>row.clientWidth,
       statusColour:getComputedStyle(pill).color,markFill:getComputedStyle(pill.querySelector('.mark')||pill).backgroundColor,
       pill:measure(pill),status:pill.textContent.trim(),kind:pill.classList[1],title:pill.title,message:row.querySelector('.message').textContent,
       messageTitle:row.querySelector('.message').title,reasonWhole:measure(row.querySelector('.message')).whole,whenWhole:measure(row.querySelector('.when')).whole,
       marks:row.querySelectorAll('.assist-mark').length,label:mark?.getAttribute('aria-label'),role:mark?.getAttribute('role'),markTitle:mark?.title,
       colour:mark?getComputedStyle(mark).color:null,fill:path?getComputedStyle(path).fill:null,
       size:svg?[svg.getBoundingClientRect().width,svg.getBoundingClientRect().height]:null,
       sameSVG:path?.getAttribute('d')===document.querySelector('#assist-mark').content.querySelector('path').getAttribute('d')};
     })};
    })()`);
    const context=JSON.stringify({width,theme,runs});
    check(runs.rows.length===cases.length&&runs.rows[0].pill.width>0&&runs.rows.every(row=>Math.abs(row.pill.width-runs.rows[0].pill.width)<.5),'run pills have unequal widths '+context);
    check(!runs.overflow&&runs.rows.every(row=>!row.overflow&&row.pill.whole&&row.reasonWhole&&row.whenWhole&&row.columns===5&&Math.abs(row.height-runs.rows[0].height)<.5),'status pills clip content or change row height '+context);
    const running=runs.rows.find(row=>row.kind==='running'),held=runs.rows.find(row=>row.kind==='held');
    check(held.statusColour===running.statusColour,'held status does not use the active palette and mark '+context);
    for(const [index,item] of cases.entries()) {
     const row=runs.rows[index],qualified=item.status==='passed'&&Boolean(item.display_reason),assisted=qualified&&item.display_reason==='assisted; not evidence';
     check(row.status===item.status&&row.kind===(qualified?'other':item.status)&&row.message===item.display_reason&&row.messageTitle===item.display_reason,'status or reason changed '+context);
     check(row.title===(qualified?item.display_reason:'')&&row.title.length<=40,'qualified pass lost its bounded reason tooltip '+context);
     check(row.marks===Number(assisted),'assisted pass lacks its wrench or another run gained one '+context);
     if(assisted) {
      const rgb=row.colour.match(/[\d.]+/g).slice(0,3).map(Number);
      check(row.label==='assisted: not evidence'&&row.role==='img'&&row.markTitle===row.label,'assisted wrench lacks its accessible reason '+context);
      check(row.sameSVG&&row.fill===row.colour&&row.size.every(size=>size===11)&&rgb[0]>rgb[2]&&rgb[1]>rgb[2],'assisted wrench is not the existing yellow SVG '+context);
     }
    }
    if(width===320&&theme==='light') {
     const {nodes}=await client.cdp('Accessibility.getFullAXTree');
     check(nodes.some(node=>!node.ignored&&node.role?.value==='image'&&node.name?.value==='assisted: not evidence'),'assisted reason absent from accessibility tree');
    }
    if([320,1024].includes(width)&&['light','dark'].includes(theme)) {
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
     await writeFile(`${client.artifacts}/status-pills-${width}-${theme}.png`,Buffer.from(shot.data,'base64'));
    }
    const pages=[];
    for(const [path,selector] of [['/repos?view=all','.repos .state'],['/runs/22222222','.run-summary .state']]) {
     await client.loaded(path,selector);
     const page=await client.evaluate(`(()=>{
      screen.controller.abort();
      return {path:location.pathname,overflow:document.documentElement.scrollWidth>innerWidth,
       pills:Array.from(document.querySelectorAll(${JSON.stringify(selector)})).filter(node=>node.checkVisibility()).map(node=>{
        const box=node.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(node);
        return {width:box.width,whole:Array.from(range.getClientRects()).filter(rect=>rect.width).every(rect=>rect.left>=box.left-.5&&rect.right<=box.right+.5)};
       })};
     })()`);
     check(!page.overflow&&(page.pills.length||path.startsWith('/repos')&&width<1000)&&page.pills.every(pill=>pill.whole&&(width<600||Math.abs(pill.width-runs.rows[0].pill.width)<.5)),'repository or header pills differ or overflow '+JSON.stringify({width,theme,page,runsWidth:runs.rows[0].pill.width}));
     pages.push(page);
    }
    results.push({width,theme,runs,pages});
   }
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
  await client.evaluate(`theme('auto')`);
 }
}

async function statusExplanations(client) {
 await client.loaded('/issues/42','.issue h1');
 const key=await client.evaluate(`(()=>{const pill=workChip('landed');main.append(pill);pill.querySelector('button').scrollIntoView({block:'center'});return pill.querySelector('button').getAttribute('aria-describedby');})()`);
 const point=await client.evaluate(`(()=>{const r=main.querySelector('.state.landed button').getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2};})()`);
 await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',...point});
 const hover=await client.evaluate(`(()=>{const tip=document.getElementById(${JSON.stringify(key)}),button=main.querySelector('.state.landed button'),r=button.getBoundingClientRect();return {open:tip.matches(':popover-open'),text:tip.textContent,hover:button.matches(':hover'),button:{x:r.x,y:r.y,width:r.width,height:r.height},height:innerHeight,scrollY,hit:document.elementFromPoint(${point.x},${point.y})?.className};})()`);
 check(hover.open&&hover.text==='On main, waiting for the next release.','status explanation missing on hover '+JSON.stringify(hover));
 await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',x:0,y:0});
 await client.evaluate(`main.querySelector('.state.landed button').focus()`);
 check(await client.evaluate(`document.getElementById(${JSON.stringify(key)}).matches(':popover-open')`),'status explanation missing on keyboard focus');
 await client.evaluate(`main.querySelector('.state.landed button').blur();main.querySelector('.state.landed button').click()`);
 check(await client.evaluate(`document.getElementById(${JSON.stringify(key)}).matches(':popover-open')`),'status explanation missing on tap');
}
