import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {themeBehavior,themeContrast} from './theme-browser.mjs';
import {headerLabel} from './header-labels.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function headerGlyphs(client) {
 const results={themes:await themeBehavior(client),geometry:[],keyboard:[]};
 try {
  for(const width of [320,360,760,1000,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for(const [selection,label,count] of [['*','all',null],['','none','0'],['origin','1','1'],['origin,mirror','2','2'],['origin,mirror,empty','all',null]]) {
    await client.loaded('/repos?view=all&upstreams='+selection,'header:not([hidden])');await client.evaluate('screen.reading');
    await classicScrollbar(client,17);
    for(const palette of ['light','dark']) {
     const facts=await client.evaluate(`(()=>{
      theme(${JSON.stringify(palette)});
      const header=document.querySelector('header'),box=header.getBoundingClientRect();
      const controls=['#theme','#upstream-toggle'].map(selector=>{
       const node=header.querySelector(selector),svg=node.querySelector('svg'),r=node.getBoundingClientRect(),symbol=svg?.querySelector('path'),paint=symbol?getComputedStyle(symbol):null,size=svg?.getBoundingClientRect();
       const cutouts=selector==='#upstream-toggle'&&symbol?[[5,29,true],[29,5,true],[40.5,18,false],[18,41,false],[40.5,41,false]].every(([x,y,ink])=>symbol.isPointInFill(new DOMPoint(x,y))===ink):false;
       return {selector,label:node.getAttribute('aria-label'),title:node.title,svg:svg?.namespaceURI==='http://www.w3.org/2000/svg'&&svg.getAttribute('aria-hidden')==='true',text:node.textContent,
        height:r.height,glyphWidth:size?.width,glyphHeight:size?.height,fill:paint?.fill,stroke:paint?.stroke,cutouts,transform:symbol?.getAttribute('transform')};
      });
      const pieces=[...header.querySelectorAll('.brand,nav,#server,#upstream-picker,#theme,#signout')].filter(n=>n.checkVisibility()).map(n=>{const r=n.getBoundingClientRect();return {id:n.id||n.className||n.tagName,left:r.left,right:r.right,center:r.top+r.height/2};});
      const badge=header.querySelector('#upstream-count');
      const labels=[...header.querySelectorAll('nav a,.brand,#signout')].map(n=>(${headerLabel.toString()})(n,header,document.documentElement.clientWidth));
      return {textColor:getComputedStyle(header).color,labels,client:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth,height:box.height,controls,pieces,count:badge.checkVisibility()?badge.textContent:null,signout:header.querySelector('#signout').getBoundingClientRect().height};
     })()`);
     const contrast=await themeContrast(client);
     const row={width,palette,selection,contrast:contrast.glyphs,...facts};results.geometry.push(row);
     check(facts.controls.every(c=>c.svg&&c.height===facts.signout)&&contrast.glyphs.length===2&&contrast.glyphs.every(g=>g.ratio>=3),'header glyphs must be inline SVG with matching height and contrast >= 3 '+JSON.stringify(row));
     const git=facts.controls[1],paletteGlyph=facts.controls[0];
     check(git.fill===facts.textColor&&git.stroke==='none'&&git.cutouts&&git.transform==='translate(10 10) rotate(-45 29 29)'&&git.glyphWidth===paletteGlyph.glyphWidth&&git.glyphHeight===paletteGlyph.glyphHeight,'Git glyph must be the filled cutout mark in header currentColor at palette size '+JSON.stringify(row));
     check(facts.controls[0].label==='Theme: '+palette&&facts.controls[1].label==='Upstreams: '+label&&facts.controls.every(c=>c.title===c.label),'glyph labels and titles must name the current state '+JSON.stringify(row));
     check(facts.count===count&&facts.controls[0].text===''&&facts.controls[1].text===(count??''),'upstream glyph count must appear only for a subset '+JSON.stringify(row));
     check(facts.labels.every(label=>label.whole&&!label.breaks.length)&&facts.scroll<=facts.client&&facts.pieces.every((p,i)=>p.left>=0&&p.right<=facts.client+.5&&Math.abs(p.center-facts.pieces[0].center)<1&&(!i||p.left>=facts.pieces[i-1].right-.5)),'header must stay on one line without overlap at 320px and wider '+JSON.stringify(row));
     if([320,1440].includes(width)&&selection==='*') {
      const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
      await writeFile(`${client.artifacts}/glyphs-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
     }
    }
   }
  }
  await client.loaded('/runs?upstreams=*','header:not([hidden])');await client.evaluate('screen.reading');
  await client.cdp('Page.bringToFront');
  for(const selector of ['#theme','#upstream-toggle']) {
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
   await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
   await client.evaluate(`document.querySelector(${JSON.stringify(selector)}).focus()`);
   const focus=await client.evaluate(`(()=>{const n=document.activeElement,s=getComputedStyle(n);return {id:n.id,visible:n.matches(':focus-visible'),outline:s.outlineStyle,width:parseFloat(s.outlineWidth)};})()`);
   check(focus.id===selector.slice(1)&&focus.visible&&focus.outline!=='none'&&focus.width>=2,'glyph keyboard focus must stay visible '+JSON.stringify(focus));
   const state=()=>client.evaluate(selector==='#theme'?'document.documentElement.dataset.theme':`document.querySelector('#upstream-toggle').getAttribute('aria-expanded')`);
   const before=await state();
   for(const [key,code,value] of [['Enter','Enter',13],[' ','Space',32]]) {
    for(const type of ['keyDown','keyUp'])await client.cdp('Input.dispatchKeyEvent',{type,key,code,windowsVirtualKeyCode:value,...(type==='keyDown'?{text:key==='Enter'?'\r':' ',unmodifiedText:key==='Enter'?'\r':' '}:{})});
    const after=await state();results.keyboard.push({selector,key,before,after});
    check(key==='Enter'?after!==before:after===before,'glyph must activate with Enter and Space '+JSON.stringify(results.keyboard.at(-1)));
   }
  }
  return results;
 } finally {
  await writeFile(client.artifacts+'/header-glyphs.json',JSON.stringify(results,null,2)+'\n');
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
