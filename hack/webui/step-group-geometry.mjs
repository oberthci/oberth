import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

// Exercise the stored plan through the real renderer, including adjacent groups.
export async function stepGroupGeometry(client) {
 const results=[];
 for(const width of [320,375,768,1280,1440]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/88888888','.parallel-steps');
  for(const palette of ['light','dark'])for(const selected of ['inside','group-last','outside']) {
   const result=await client.evaluate(`(()=>{
    theme(${JSON.stringify(palette)});
    const rail=document.querySelector('.steps'),groups=[...rail.querySelectorAll('.parallel-steps')],rows=[...rail.querySelectorAll('a.row')];
    const group=groups.find(g=>g.querySelectorAll('a.row').length>=3),members=[...group.querySelectorAll('a.row')];
    const chosen=${JSON.stringify(selected)}==='inside'?members[1]:${JSON.stringify(selected)}==='group-last'?members.at(-1):rows.find(r=>!r.closest('.parallel-steps'));
    chosen.click();window.scrollTo(0,0);
    const box=rail.getBoundingClientRect(),origin=box.left+rail.clientLeft;
    const measure=row=>{
     const r=row.getBoundingClientRect(),s=getComputedStyle(row),name=row.querySelector('.step-name'),range=document.createRange();range.selectNodeContents(name);
     return {key:row.dataset.key,left:r.left-origin,right:r.right-origin,width:r.width,height:r.height,indent:row.querySelector('.step-label').getBoundingClientRect().left-origin,divider:s.borderTopWidth,dividerColor:s.borderTopColor,radius:s.borderRadius,nameWhole:range.getBoundingClientRect().width<=name.getBoundingClientRect().width+.5,nameRight:name.getBoundingClientRect().right<=box.right,selected:row.getAttribute('aria-current')==='step'};
    };
    const accent=getComputedStyle(chosen,'::before');
    return {rows:rows.map(measure),groups:groups.map(g=>{const r=g.getBoundingClientRect(),line=g.querySelector('.parallel-rail'),l=line.getBoundingClientRect();return {left:l.left-origin,width:l.width,top:l.top-r.top,bottom:r.bottom-l.bottom,first:rows.indexOf(g.querySelector('a.row'))};}),accent:{left:accent.left,width:accent.width,top:accent.top,bottom:accent.bottom,color:accent.backgroundColor,z:Number(accent.zIndex),railZ:Number(getComputedStyle(group.querySelector('.parallel-rail')).zIndex)},selected:chosen.dataset.key,position:getComputedStyle(rail).position,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(result.groups.every(g=>g.left===0&&g.width===1),'group line must stand at x = 0 '+JSON.stringify({width,result}));
   check(result.rows.every(r=>r.height===36&&Math.abs(r.indent-result.rows[0].indent)<.5),'grouped and single rows must have equal indent '+JSON.stringify({width,result}));
   check(result.rows.every((r,i)=>Math.abs(r.left)<.5&&r.width===result.rows[0].width&&(!i||r.divider==='1px'&&r.dividerColor!=='rgba(0, 0, 0, 0)')),'step dividers must cross the full list between groups '+JSON.stringify({width,result}));
   check(result.rows.slice(0,-1).every(r=>r.radius==='0px'),'only the last row in the box may round its corner '+JSON.stringify({width,result}));
   check(result.groups.every(g=>g.top>=4&&g.bottom>=4),'neighbouring groups must retain visible line ends '+JSON.stringify({width,result}));
   check(result.accent.left==='0px'&&result.accent.width==='3px'&&result.accent.top==='0px'&&result.accent.bottom==='0px'&&result.accent.z>result.accent.railZ&&result.rows.find(r=>r.key===result.selected)?.selected,'selected accent must replace the white line with a straight bar '+JSON.stringify({width,result}));
   check(result.rows.every(r=>r.nameWhole&&r.nameRight)&&!result.overflow&&result.position===(width<700?'static':'sticky'),'step names must stay whole on a single line in the sticky rail '+JSON.stringify({width,result}));
   const clip=await client.evaluate(`(()=>{const b=document.querySelector('.steps').getBoundingClientRect();return {x:b.x+scrollX,y:b.y+scrollY,width:b.width,height:b.height,scale:1};})()`);
   const capture=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip});
   await writeFile(`${client.artifacts}/step-groups-${width}-${palette}-${selected}.png`,Buffer.from(capture.data,'base64'));
   results.push({width,palette,selected,...result});
  }
 }
 await writeFile(client.artifacts+'/step-group-geometry.json',JSON.stringify(results,null,2)+'\n');
 return results;
}
